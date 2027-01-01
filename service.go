package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	misfireGraceWindow    = time.Minute
	maxSchedulerSleep     = 5 * time.Second
	minSchedulerTickDelay = 50 * time.Millisecond
)

// TaskService is the core backend service bound to the Svelte UI via MyGo.
type TaskService struct {
	mu                sync.Mutex
	dataDir           string
	logsDir           string
	store             *Store
	settings          AppSettings
	tasks             map[string]Task
	running           map[string]bool
	deliveryActive    map[string]bool
	pendingDeliveries bool
	nextDeliveryAt    time.Time
	deliveryEpoch     uint64
	sem               chan struct{}
	wakeCh            chan struct{}
	stopCh            chan struct{}
	stopOnce          sync.Once
	revision          atomic.Uint64
	telegramAPIBase   string
	githubAPIBase     string
	appVersion        string
	bundlePath        string

	subMu       sync.Mutex
	nextSubID   uint64
	subscribers map[uint64]chan uint64

	updateMu       sync.Mutex
	latestUpdate   *UpdateInfo
	updateProgress UpdateProgress

	// Desktop hooks wired by main.go (nil in headless tests).
	onStateChange func()
	openPath      func(path string) error
	openExternal  func(url string) error
	pickDirectory func() (string, error)
	pickFile      func() (string, error)
	setLoginItem  func(enabled bool) error
	notifyDesktop func(title, body string)
	relaunchApp   func()
}

func newTaskService() (*TaskService, error) {
	dataDir, err := os.UserConfigDir()
	if err != nil {
		dataDir = "."
	}
	dataDir = filepath.Join(dataDir, "TaskPod")
	return newTaskServiceWithDir(dataDir)
}

func newTaskServiceWithDir(dataDir string) (*TaskService, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	logsDir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		return nil, err
	}
	store, err := openStore(filepath.Join(dataDir, "taskpod.db"))
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	settings, err := store.LoadSettings(ctx)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	storedTasks, err := store.ListTasks(ctx)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	tasks := make(map[string]Task, len(storedTasks))
	var (
		startupUpdated       []Task
		startupStatusChanged []bool
	)
	now := time.Now()
	for _, t := range storedTasks {
		if t.Status == StatusActive && t.Schedule.Kind != "manual" {
			if t.NextRunAt.IsZero() {
				t.NextRunAt = nextRun(t, now)
				startupUpdated = append(startupUpdated, t)
				startupStatusChanged = append(startupStatusChanged, false)
			} else if !t.NextRunAt.After(now) {
				statusChanged := skipMissedRun(&t, now)
				startupUpdated = append(startupUpdated, t)
				startupStatusChanged = append(startupStatusChanged, statusChanged)
			}
		}
		tasks[t.ID] = t
	}
	if len(startupUpdated) > 0 {
		_ = store.SaveTaskStateBatch(ctx, startupUpdated, startupStatusChanged)
	}
	hasPending, nextDeliveryAt, _ := store.NextPendingDelivery(ctx)
	maxConc := settings.MaxConcurrency
	if maxConc <= 0 {
		maxConc = 4
	}
	svc := &TaskService{
		dataDir:           dataDir,
		logsDir:           logsDir,
		store:             store,
		settings:          settings,
		tasks:             tasks,
		running:           make(map[string]bool),
		deliveryActive:    make(map[string]bool),
		pendingDeliveries: hasPending,
		nextDeliveryAt:    nextDeliveryAt,
		sem:               make(chan struct{}, maxConc),
		wakeCh:            make(chan struct{}, 1),
		stopCh:            make(chan struct{}),
		subscribers:       make(map[uint64]chan uint64),
		appVersion:        fallbackAppVer,
		updateProgress:    UpdateProgress{Stage: "idle"},
	}
	svc.revision.Store(1)
	return svc, nil
}

func (s *TaskService) wakeScheduler() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *TaskService) nextSchedulerWait(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()

	wait := maxSchedulerSleep
	for id, t := range s.tasks {
		if t.Status != StatusActive || t.Schedule.Kind == "manual" || s.running[id] {
			continue
		}
		if t.NextRunAt.IsZero() {
			return minSchedulerTickDelay
		}
		d := t.NextRunAt.Sub(now)
		if d <= 0 {
			return minSchedulerTickDelay
		}
		if d < wait {
			wait = d
		}
	}
	if s.pendingDeliveries {
		if s.nextDeliveryAt.IsZero() {
			return minSchedulerTickDelay
		}
		d := s.nextDeliveryAt.Sub(now)
		if d <= 0 {
			return minSchedulerTickDelay
		}
		if d < wait {
			wait = d
		}
	}
	if wait < minSchedulerTickDelay {
		return minSchedulerTickDelay
	}
	return wait
}

func (s *TaskService) startScheduler() {
	go func() {
		timer := time.NewTimer(s.nextSchedulerWait(time.Now()))
		defer timer.Stop()
		for {
			select {
			case now := <-timer.C:
				s.tickTasks(now)
				s.tickDeliveries(now)
			case <-s.wakeCh:
				now := time.Now()
				s.tickTasks(now)
				s.tickDeliveries(now)
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-s.stopCh:
				return
			}
			timer.Reset(s.nextSchedulerWait(time.Now()))
		}
	}()
}

func (s *TaskService) Shutdown() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		if s.store != nil {
			_ = s.store.Close()
		}
	})
}

func (s *TaskService) GetRevision() uint64 {
	return s.revision.Load()
}

func (s *TaskService) subscribeStateChanges() (<-chan uint64, func()) {
	ch := make(chan uint64, 1)
	s.subMu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.subscribers[id] = ch
	s.subMu.Unlock()
	return ch, func() {
		s.subMu.Lock()
		delete(s.subscribers, id)
		s.subMu.Unlock()
	}
}

func (s *TaskService) emitStateChange() {
	rev := s.revision.Add(1)

	s.subMu.Lock()
	for _, ch := range s.subscribers {
		select {
		case ch <- rev:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- rev:
			default:
			}
		}
	}
	s.subMu.Unlock()

	s.mu.Lock()
	cb := s.onStateChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (s *TaskService) computeSummaryLocked() TraySummary {
	var sum TraySummary
	for _, t := range s.tasks {
		if t.Status == StatusArchived {
			continue
		}
		sum.TotalCount++
		if s.running[t.ID] {
			sum.RunningCount++
		}
		if t.Schedule.Kind == "manual" && t.Status != StatusErrorPaused {
			sum.ManualCount++
		}
		switch t.Status {
		case StatusActive:
			sum.ActiveCount++
			if t.LastStatus == "matched" {
				sum.MatchedCount++
			}
		case StatusMatchedStopped:
			sum.MatchedCount++
		case StatusErrorPaused:
			sum.ErrorCount++
		case StatusPaused:
			if t.Schedule.Kind != "manual" {
				sum.PausedCount++
			}
		}
		if t.Status != StatusErrorPaused && t.LastStatus == "error" {
			sum.ErrorCount++
		}
	}
	return sum
}

func (s *TaskService) sortedTasksLocked() []Task {
	out := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		t.IsRunning = s.running[t.ID]
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// GetDashboard returns tasks, tray summary, and state revision in a single lock & roundtrip.
func (s *TaskService) GetDashboard() DashboardSnapshot {
	s.mu.Lock()
	tasks := s.sortedTasksLocked()
	sum := s.computeSummaryLocked()
	s.mu.Unlock()
	return DashboardSnapshot{
		Tasks:    tasks,
		Summary:  sum,
		Revision: s.revision.Load(),
	}
}

func (s *TaskService) ListTasks() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedTasksLocked()
}

func (s *TaskService) GetSummary() TraySummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.computeSummaryLocked()
}

func (s *TaskService) GetTask(id string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, errors.New("任务不存在")
	}
	t.IsRunning = s.running[t.ID]
	return t, nil
}

// ImportTaskFile imports a .zip task package or a single script/binary encoded as base64.
func (s *TaskService) ImportTaskFile(fileName, contentBase64 string) (Task, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(contentBase64))
	if err != nil {
		return Task{}, errors.New("文件内容解码失败")
	}
	if len(raw) == 0 {
		return Task{}, errors.New("文件内容不能为空")
	}
	s.mu.Lock()
	defaultTimeout := s.settings.DefaultTimeoutSec
	s.mu.Unlock()

	var task Task
	if strings.HasSuffix(strings.ToLower(fileName), ".zip") || bytes.HasPrefix(raw, []byte{'P', 'K', 3, 4}) {
		task, err = importTaskZip(s.dataDir, raw, defaultTimeout)
	} else {
		task, err = importSingleTaskFile(s.dataDir, fileName, raw, defaultTimeout)
	}
	if err != nil {
		return Task{}, err
	}
	return s.persistNewTask(task)
}

func (s *TaskService) ImportTaskDirectory(dirPath string) (Task, error) {
	s.mu.Lock()
	defaultTimeout := s.settings.DefaultTimeoutSec
	s.mu.Unlock()
	task, err := importTaskDirectory(s.dataDir, dirPath, defaultTimeout)
	if err != nil {
		return Task{}, err
	}
	return s.persistNewTask(task)
}

func (s *TaskService) PickAndImportDirectory() (Task, error) {
	s.mu.Lock()
	picker := s.pickDirectory
	s.mu.Unlock()
	if picker == nil {
		return Task{}, errors.New("当前环境不支持目录选择窗口")
	}
	dir, err := picker()
	if err != nil {
		return Task{}, err
	}
	if strings.TrimSpace(dir) == "" {
		return Task{}, nil
	}
	return s.ImportTaskDirectory(dir)
}

// PickLocalFile opens a native file chooser and returns the selected absolute file path.
func (s *TaskService) PickLocalFile() (string, error) {
	s.mu.Lock()
	picker := s.pickFile
	s.mu.Unlock()
	if picker == nil {
		return "", errors.New("当前环境不支持文件选择窗口")
	}
	return picker()
}

// CreateTask creates an inline Shell/Python script task or links an existing local binary/script.
func (s *TaskService) CreateTask(input CreateTaskInput) (Task, error) {
	s.mu.Lock()
	defaultTimeout := s.settings.DefaultTimeoutSec
	s.mu.Unlock()

	var (
		task Task
		err  error
	)
	if strings.TrimSpace(input.BinaryPath) != "" || normalizeRuntime(input.Runtime) == RuntimeBinary {
		task, err = createLinkedTask(s.dataDir, input, defaultTimeout)
	} else {
		task, err = createInlineTask(s.dataDir, input, defaultTimeout)
	}
	if err != nil {
		return Task{}, err
	}
	return s.persistNewTask(task)
}

func (s *TaskService) persistNewTask(task Task) (Task, error) {
	if err := s.store.SaveTask(context.Background(), task); err != nil {
		if task.PackageDir != "" {
			_ = os.RemoveAll(task.PackageDir)
		}
		return Task{}, err
	}
	s.mu.Lock()
	s.tasks[task.ID] = task
	s.mu.Unlock()
	s.emitStateChange()
	return task, nil
}

func (s *TaskService) GetTaskScript(id string) (string, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	s.mu.Unlock()
	if !ok {
		return "", errors.New("任务不存在")
	}
	return readTaskScript(task)
}

func (s *TaskService) SaveTaskScript(id, content string) error {
	s.mu.Lock()
	task, ok := s.tasks[id]
	s.mu.Unlock()
	if !ok {
		return errors.New("任务不存在")
	}
	return saveTaskScript(task, content)
}

func (s *TaskService) PreviewCron(expr string, count int) ([]string, error) {
	return previewCronTimes(expr, time.Now(), count)
}

func (s *TaskService) DetectRuntimes() RuntimeInfo {
	s.mu.Lock()
	cfg := s.settings
	s.mu.Unlock()
	return detectRuntimes(cfg)
}

func (s *TaskService) GetSystemProxy() SystemProxyInfo {
	return detectSystemProxy()
}

func (s *TaskService) UpdateTaskSettings(id string, settings TaskSettings) (Task, error) {
	switch settings.Kind {
	case "once":
		if strings.TrimSpace(settings.StartAt) != "" {
			if _, err := time.Parse(time.RFC3339, strings.TrimSpace(settings.StartAt)); err != nil {
				return Task{}, errors.New("单次执行时间格式无效")
			}
		}
	case "interval":
		if settings.EverySeconds < 1 {
			return Task{}, errors.New("循环间隔至少为 1 秒")
		}
	case "cron":
		if _, err := parseCron(settings.CronExpr); err != nil {
			return Task{}, err
		}
	case "manual":
	default:
		return Task{}, errors.New("无效的调度类型")
	}

	if interp := strings.TrimSpace(settings.Interpreter); interp != "" {
		if _, err := splitCommandTokens(interp); err != nil {
			return Task{}, fmt.Errorf("解释器格式无效: %w", err)
		}
	}
	if settings.OnMatch != "stop" && settings.OnMatch != "continue" {
		settings.OnMatch = "stop"
	}
	if settings.OnError != "retry" && settings.OnError != "continue" && settings.OnError != "pause" {
		settings.OnError = "continue"
	}
	policy := settings.NotifyPolicy
	if policy != "first_match" && policy != "on_change" && policy != "every_match" {
		policy = "first_match"
	}
	if settings.NotifyCooldownSeconds < 0 {
		settings.NotifyCooldownSeconds = 0
	}
	cfgJSON := strings.TrimSpace(settings.ConfigJSON)
	if cfgJSON == "" {
		cfgJSON = "{}"
	}
	if !json.Valid([]byte(cfgJSON)) {
		return Task{}, errors.New("任务 JSON 配置格式无效")
	}

	s.mu.Lock()
	task, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return Task{}, errors.New("任务不存在")
	}
	if name := strings.TrimSpace(settings.Name); name != "" {
		task.Name = name
	}
	task.Description = strings.TrimSpace(settings.Description)
	if strings.TrimSpace(settings.Runtime) != "" {
		task.Runtime = normalizeRuntime(settings.Runtime)
	}
	task.Interpreter = strings.TrimSpace(settings.Interpreter)
	task.Args = cleanArgs(settings.Args)
	task.Env = cleanEnvVars(settings.Env)
	task.WorkingDir = strings.TrimSpace(settings.WorkingDir)
	task.OutputMode = normalizeOutputMode(settings.OutputMode)
	task.Schedule = Schedule{
		Kind:         settings.Kind,
		EverySeconds: settings.EverySeconds,
		CronExpr:     strings.TrimSpace(settings.CronExpr),
		StartAt:      strings.TrimSpace(settings.StartAt),
	}
	task.OnMatch = settings.OnMatch
	task.OnError = settings.OnError
	if settings.ErrorThreshold > 0 {
		task.ErrorThreshold = settings.ErrorThreshold
	}
	if settings.TimeoutSecond > 0 {
		task.TimeoutSecond = settings.TimeoutSecond
	}
	task.NotifyChannels = normalizeChannels(settings.NotifyChannels)
	task.NotifyEvents = normalizeNotifyEvents(settings.NotifyEvents, nil)
	task.NotifyPolicy = policy
	task.NotifyCooldownSeconds = settings.NotifyCooldownSeconds
	task.ConfigJSON = compactJSON(json.RawMessage(cfgJSON))

	if task.Schedule.Kind == "manual" {
		if task.Status == StatusActive {
			task.Status = StatusPaused
		}
		task.NextRunAt = time.Time{}
	} else if task.Status == StatusActive {
		task.NextRunAt = nextRun(task, time.Now())
	}
	s.tasks[id] = task
	s.mu.Unlock()

	if err := s.store.SaveTask(context.Background(), task); err != nil {
		return Task{}, err
	}
	s.wakeScheduler()
	s.emitStateChange()
	return task, nil
}

func (s *TaskService) SetTaskActive(id string, active bool) (Task, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return Task{}, errors.New("任务不存在")
	}
	if task.Status == StatusArchived {
		s.mu.Unlock()
		return Task{}, errors.New("归档任务不能直接启动")
	}
	if active && task.Schedule.Kind == "manual" {
		s.mu.Unlock()
		return Task{}, errors.New("手动模式任务请点击“立即运行”，或先修改定时计划")
	}
	if active {
		if task.Schedule.Kind == "cron" {
			if _, err := parseCron(task.Schedule.CronExpr); err != nil {
				s.mu.Unlock()
				return Task{}, err
			}
		}
		task.Status = StatusActive
		task.ConsecutiveErrors = 0
		task.NextRunAt = nextRun(task, time.Now())
		if task.LastStatus == "matched" && task.NotifyPolicy == "first_match" {
			task.LastNotifiedAt = time.Time{}
		}
	} else {
		task.Status = StatusPaused
		task.NextRunAt = time.Time{}
	}
	s.tasks[id] = task
	s.mu.Unlock()

	if err := s.store.SaveTaskStatusAndState(context.Background(), task); err != nil {
		return Task{}, err
	}
	s.wakeScheduler()
	s.emitStateChange()
	return task, nil
}

func (s *TaskService) PauseAllTasks() error {
	s.mu.Lock()
	var (
		changed []Task
		flags   []bool
	)
	for id, t := range s.tasks {
		if t.Status == StatusActive {
			t.Status = StatusPaused
			t.NextRunAt = time.Time{}
			s.tasks[id] = t
			changed = append(changed, t)
			flags = append(flags, true)
		}
	}
	s.mu.Unlock()
	if err := s.store.SaveTaskStateBatch(context.Background(), changed, flags); err != nil {
		return err
	}
	s.wakeScheduler()
	s.emitStateChange()
	return nil
}

func (s *TaskService) ResumeAllTasks() error {
	now := time.Now()
	s.mu.Lock()
	var (
		changed []Task
		flags   []bool
	)
	for id, t := range s.tasks {
		if t.Schedule.Kind == "manual" {
			continue
		}
		if t.Status == StatusPaused || t.Status == StatusErrorPaused {
			t.Status = StatusActive
			t.ConsecutiveErrors = 0
			t.NextRunAt = nextRun(t, now)
			s.tasks[id] = t
			changed = append(changed, t)
			flags = append(flags, true)
		}
	}
	s.mu.Unlock()
	if err := s.store.SaveTaskStateBatch(context.Background(), changed, flags); err != nil {
		return err
	}
	s.wakeScheduler()
	s.emitStateChange()
	return nil
}

func (s *TaskService) ArchiveTask(id string) (Task, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return Task{}, errors.New("任务不存在")
	}
	task.Status = StatusArchived
	task.ArchivedAt = time.Now()
	task.NextRunAt = time.Time{}
	s.tasks[id] = task
	s.mu.Unlock()

	if err := s.store.SaveTaskStatusAndState(context.Background(), task); err != nil {
		return Task{}, err
	}
	s.emitStateChange()
	return task, nil
}

func (s *TaskService) RestoreTask(id string) (Task, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return Task{}, errors.New("任务不存在")
	}
	task.Status = StatusPaused
	task.ArchivedAt = time.Time{}
	task.NextRunAt = time.Time{}
	s.tasks[id] = task
	s.mu.Unlock()

	if err := s.store.SaveTaskStatusAndState(context.Background(), task); err != nil {
		return Task{}, err
	}
	s.emitStateChange()
	return task, nil
}

func (s *TaskService) ResetTaskState(id string) (Task, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return Task{}, errors.New("任务不存在")
	}
	if s.running[id] {
		s.mu.Unlock()
		return Task{}, errors.New("任务正在运行中，请稍后再重置状态")
	}
	task.ConsecutiveErrors = 0
	task.LastStatus = ""
	task.LastSummary = ""
	task.LastFingerprint = ""
	task.LastOutputHash = ""
	task.LastNotifiedFingerprint = ""
	task.LastNotifiedAt = time.Time{}
	task.LastStateJSON = "{}"
	task.LastDataJSON = "{}"
	task.LastError = ""
	s.tasks[id] = task
	s.mu.Unlock()

	if err := s.store.SaveTaskState(context.Background(), task); err != nil {
		return Task{}, err
	}
	s.emitStateChange()
	return task, nil
}

func (s *TaskService) DeleteTask(id string) error {
	s.mu.Lock()
	task, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return errors.New("任务不存在")
	}
	if task.Status != StatusArchived {
		s.mu.Unlock()
		return errors.New("请先归档任务，再执行永久删除")
	}
	if s.running[id] {
		s.mu.Unlock()
		return errors.New("任务仍在运行，请稍后再删除")
	}
	delete(s.tasks, id)
	s.mu.Unlock()

	if err := s.store.DeleteTask(context.Background(), id); err != nil {
		return err
	}
	if task.PackageDir != "" {
		if absPkg, err := filepath.Abs(task.PackageDir); err == nil {
			if absTasksDir, err2 := filepath.Abs(filepath.Join(s.dataDir, "tasks")); err2 == nil {
				if strings.HasPrefix(absPkg, absTasksDir+string(os.PathSeparator)) {
					_ = os.RemoveAll(absPkg)
				}
			}
		}
	}
	if s.logsDir != "" {
		_ = os.RemoveAll(filepath.Join(s.logsDir, id))
	}
	s.emitStateChange()
	return nil
}

func (s *TaskService) RunTaskNow(id string) error {
	s.mu.Lock()
	task, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return errors.New("任务不存在")
	}
	if task.Status == StatusArchived {
		s.mu.Unlock()
		return errors.New("已归档任务无法运行")
	}
	if s.running[id] {
		s.mu.Unlock()
		return errors.New("该任务正在运行中")
	}
	s.running[id] = true
	s.mu.Unlock()
	s.emitStateChange()

	go s.execute(task, true)
	return nil
}

func (s *TaskService) TestTask(id, configJSON string) (TestTaskResult, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	settings := s.settings
	s.mu.Unlock()
	if !ok {
		return TestTaskResult{}, errors.New("任务不存在")
	}
	if strings.TrimSpace(configJSON) != "" {
		if !json.Valid([]byte(configJSON)) {
			return TestTaskResult{}, errors.New("配置 JSON 格式无效")
		}
		task.ConfigJSON = compactJSON(json.RawMessage(configJSON))
	}
	execOut := runTaskScript(task, "dryrun-"+randomID(), time.Now(), settings, "")
	res := TestTaskResult{
		ExitCode:      execOut.ExitCode,
		StdoutExcerpt: execOut.StdoutExcerpt,
		StderrExcerpt: execOut.StderrExcerpt,
		DurationMs:    execOut.DurationMs,
	}
	if execOut.Err != nil {
		res.Status = "error"
		res.Error = execOut.Err.Error()
		return res, nil
	}
	res.Status = execOut.Outcome.Status
	res.Summary = execOut.Outcome.Summary
	res.Fingerprint = execOut.Outcome.Fingerprint
	return res, nil
}

func (s *TaskService) ListRuns(taskID string, limit int) ([]RunRecord, error) {
	return s.store.ListRuns(context.Background(), taskID, limit)
}

func (s *TaskService) GetRunLog(runID string) (string, error) {
	run, ok, err := s.store.GetRun(context.Background(), runID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("运行记录不存在")
	}
	if strings.TrimSpace(run.LogPath) == "" {
		return "", errors.New("该次运行没有保存完整日志文件")
	}
	absLog, err := filepath.Abs(run.LogPath)
	if err != nil {
		return "", errors.New("日志路径无效")
	}
	absLogsDir, err := filepath.Abs(s.logsDir)
	if err != nil || !strings.HasPrefix(absLog, absLogsDir+string(os.PathSeparator)) {
		return "", errors.New("日志路径超出应用日志目录")
	}
	data, err := os.ReadFile(absLog)
	if err != nil {
		return "", fmt.Errorf("无法读取日志文件: %w", err)
	}
	return string(data), nil
}

func (s *TaskService) ListDeliveries(taskID string, limit int) ([]DeliveryRecord, error) {
	return s.store.ListDeliveries(context.Background(), taskID, limit)
}

func (s *TaskService) RetryDelivery(id string) error {
	d, ok, err := s.store.GetDelivery(context.Background(), id)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("投递记录不存在")
	}
	d.Status = "pending"
	d.NextAttemptAt = time.Now()
	d.UpdatedAt = time.Now()
	if d.Attempts >= d.MaxAttempts {
		d.MaxAttempts = d.Attempts + 1
	}
	if err := s.store.SaveDelivery(context.Background(), d); err != nil {
		return err
	}
	s.notePendingDelivery(d.NextAttemptAt)
	go s.deliverRecord(d)
	return nil
}

func (s *TaskService) ExportTask(id string) (ExportResult, error) {
	s.mu.Lock()
	task, ok := s.tasks[id]
	s.mu.Unlock()
	if !ok {
		return ExportResult{}, errors.New("任务不存在")
	}
	return exportTaskZip(task)
}

func (s *TaskService) OpenTaskFolder(id string) error {
	s.mu.Lock()
	task, ok := s.tasks[id]
	opener := s.openPath
	s.mu.Unlock()
	if !ok {
		return errors.New("任务不存在")
	}
	if opener == nil {
		return errors.New("当前环境不支持打开本地目录")
	}
	target := task.PackageDir
	if task.ExternalPath && task.ScriptPath != "" {
		target = filepath.Dir(task.ScriptPath)
	} else if target == "" && task.ScriptPath != "" {
		target = filepath.Dir(task.ScriptPath)
	}
	return opener(target)
}

func (s *TaskService) GetSettings() AppSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

func (s *TaskService) UpdateSettings(cfg AppSettings) (AppSettings, error) {
	if cfg.Theme != "system" && cfg.Theme != "light" && cfg.Theme != "dark" {
		cfg.Theme = "system"
	}
	if cfg.ProxyMode != "system" && cfg.ProxyMode != "off" && cfg.ProxyMode != "custom" {
		cfg.ProxyMode = "system"
	}
	if cfg.ProxyMode == "custom" {
		if _, err := resolveCustomProxyURL(cfg); err != nil {
			return AppSettings{}, err
		}
	}
	defaults := defaultAppSettings()
	if strings.TrimSpace(cfg.DefaultShell) == "" {
		cfg.DefaultShell = defaults.DefaultShell
	}
	if cfg.DefaultTimeoutSec <= 0 {
		cfg.DefaultTimeoutSec = defaults.DefaultTimeoutSec
	}
	if cfg.DefaultMaxRetries <= 0 {
		cfg.DefaultMaxRetries = defaults.DefaultMaxRetries
	}
	if cfg.MaxConcurrency < 1 {
		cfg.MaxConcurrency = 1
	}
	if cfg.MaxConcurrency > 16 {
		cfg.MaxConcurrency = 16
	}
	if strings.TrimSpace(cfg.BarkServerURL) == "" {
		cfg.BarkServerURL = defaults.BarkServerURL
	}
	if strings.TrimSpace(cfg.TelegramTemplate) == "" {
		cfg.TelegramTemplate = defaults.TelegramTemplate
	}
	if strings.TrimSpace(cfg.BarkLevel) == "" {
		cfg.BarkLevel = defaults.BarkLevel
	}
	if cfg.EmailTLSMode != "tls" && cfg.EmailTLSMode != "starttls" && cfg.EmailTLSMode != "none" {
		cfg.EmailTLSMode = defaults.EmailTLSMode
	}
	if cfg.EmailSMTPPort <= 0 {
		switch cfg.EmailTLSMode {
		case "starttls":
			cfg.EmailSMTPPort = 587
		case "none":
			cfg.EmailSMTPPort = 25
		default:
			cfg.EmailSMTPPort = 465
		}
	}

	s.mu.Lock()
	prev := s.settings
	loginSetter := s.setLoginItem
	s.mu.Unlock()

	if loginSetter != nil && cfg.LaunchAtLogin != prev.LaunchAtLogin {
		if err := loginSetter(cfg.LaunchAtLogin); err != nil {
			return AppSettings{}, fmt.Errorf("设置开机自启动失败: %w", err)
		}
	}

	if err := s.store.SaveSettings(context.Background(), cfg); err != nil {
		return AppSettings{}, err
	}

	s.mu.Lock()
	s.settings = cfg
	if cap(s.sem) != cfg.MaxConcurrency {
		s.sem = make(chan struct{}, cfg.MaxConcurrency)
	}
	s.mu.Unlock()

	s.emitStateChange()
	return cfg, nil
}

func (s *TaskService) TestNotification(channel string) error {
	s.mu.Lock()
	settings := s.settings
	tgBase := s.telegramAPIBase
	s.mu.Unlock()

	payload := notificationPayload{
		Event:      "test",
		TaskID:     "test",
		TaskName:   "TaskPod 测试通知",
		RunID:      "test-" + randomID(),
		Status:     "success",
		Summary:    "这是一条来自 TaskPod 的测试通知，用于验证通知渠道与代理配置是否正常。",
		ExitCode:   0,
		DurationMs: 12,
		Time:       time.Now().Format("2006-01-02 15:04:05"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return sendDelivery(ctx, settings, tgBase, channel, payload)
}

func (s *TaskService) GetAppVersion() string {
	s.mu.Lock()
	v := s.appVersion
	s.mu.Unlock()
	return currentAppVersion(v)
}

func (s *TaskService) OpenExternalURL(rawURL string) error {
	u := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return errors.New("仅允许打开 HTTP/HTTPS 链接")
	}
	s.mu.Lock()
	opener := s.openExternal
	s.mu.Unlock()
	if opener == nil {
		return errors.New("当前环境不支持打开外部浏览器")
	}
	return opener(u)
}

func (s *TaskService) CheckForUpdate() (UpdateInfo, error) {
	s.mu.Lock()
	settings := s.settings
	apiBase := s.githubAPIBase
	ver := currentAppVersion(s.appVersion)
	bundleOverride := s.bundlePath
	s.mu.Unlock()

	client, err := buildHTTPClient(settings, 20*time.Second)
	if err != nil {
		return UpdateInfo{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rel, err := fetchLatestGitHubRelease(ctx, client, apiBase, "", githubRepoSlug)
	if err != nil {
		return UpdateInfo{}, err
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if latest == "" {
		return UpdateInfo{}, errors.New("最新 Release 缺少版本号标签")
	}

	zipAsset, sumsAsset := selectMacOSZipAsset(rel.Assets, runtime.GOARCH)
	bundlePath := bundleOverride
	inBundle := bundlePath != ""
	if !inBundle {
		bundlePath, inBundle = currentAppBundlePath()
	}

	info := UpdateInfo{
		CurrentVersion: ver,
		LatestVersion:  latest,
		HasUpdate:      compareSemver(ver, latest) < 0,
		CanSelfUpdate:  runtime.GOOS == "darwin" && inBundle && zipAsset != nil && canWriteBundleParent(bundlePath),
		ReleaseName:    strings.TrimSpace(rel.Name),
		ReleaseNotes:   strings.TrimSpace(rel.Body),
		ReleaseURL:     strings.TrimSpace(rel.HTMLURL),
		PublishedAt:    strings.TrimSpace(rel.PublishedAt),
	}
	if zipAsset != nil {
		info.AssetName = zipAsset.Name
		info.AssetSize = zipAsset.Size
		info.DownloadURL = zipAsset.BrowserDownloadURL
	}
	if sumsAsset != nil {
		info.ChecksumsURL = sumsAsset.BrowserDownloadURL
	}

	s.updateMu.Lock()
	copied := info
	s.latestUpdate = &copied
	s.updateMu.Unlock()
	return info, nil
}

func (s *TaskService) GetUpdateProgress() UpdateProgress {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	return s.updateProgress
}

func (s *TaskService) setUpdateProgress(p UpdateProgress) {
	s.updateMu.Lock()
	s.updateProgress = p
	s.updateMu.Unlock()
}

func (s *TaskService) DownloadAndInstallUpdate() error {
	s.updateMu.Lock()
	cached := s.latestUpdate
	curStage := s.updateProgress.Stage
	s.updateMu.Unlock()

	if curStage == "downloading" || curStage == "verifying" || curStage == "extracting" || curStage == "installing" {
		return errors.New("正在下载或安装更新，请稍候")
	}

	var info UpdateInfo
	if cached != nil && cached.DownloadURL != "" {
		info = *cached
	} else {
		fetched, err := s.CheckForUpdate()
		if err != nil {
			return err
		}
		info = fetched
	}
	if !info.HasUpdate {
		return errors.New("当前已是最新版本")
	}
	if info.DownloadURL == "" {
		return errors.New("该版本未提供当前架构的 macOS 更新包，请前往 GitHub 手动下载")
	}

	s.mu.Lock()
	settings := s.settings
	bundlePath := s.bundlePath
	relaunch := s.relaunchApp
	s.mu.Unlock()
	if bundlePath == "" {
		var ok bool
		bundlePath, ok = currentAppBundlePath()
		if !ok {
			return errors.New("当前为开发运行模式，仅打包后的 .app 支持一键自动更新")
		}
	}
	if !canWriteBundleParent(bundlePath) {
		return errors.New("当前应用所在目录无写入权限，请前往 GitHub Release 手动下载覆盖")
	}

	s.setUpdateProgress(UpdateProgress{
		Stage:      "downloading",
		Percent:    0,
		TotalBytes: info.AssetSize,
		Message:    fmt.Sprintf("正在下载 v%s…", info.LatestVersion),
	})

	tmpDir, err := os.MkdirTemp("", "taskpod-update-")
	if err != nil {
		s.setUpdateProgress(UpdateProgress{Stage: "error", Error: err.Error()})
		return err
	}
	defer os.RemoveAll(tmpDir)

	client, err := buildHTTPClient(settings, 10*time.Minute)
	if err != nil {
		s.setUpdateProgress(UpdateProgress{Stage: "error", Error: err.Error()})
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	zipPath := filepath.Join(tmpDir, info.AssetName)
	actualSHA, err := downloadFileWithSHA256(ctx, client, info.DownloadURL, zipPath, info.AssetSize, func(done, total int64) {
		pct := 0
		if total > 0 {
			pct = int(done * 100 / total)
			if pct > 100 {
				pct = 100
			}
		}
		s.setUpdateProgress(UpdateProgress{
			Stage:           "downloading",
			Percent:         pct,
			DownloadedBytes: done,
			TotalBytes:      total,
			Message:         fmt.Sprintf("正在下载 v%s (%d%%)…", info.LatestVersion, pct),
		})
	})
	if err != nil {
		s.setUpdateProgress(UpdateProgress{Stage: "error", Error: err.Error()})
		return err
	}

	s.setUpdateProgress(UpdateProgress{
		Stage:   "verifying",
		Percent: 100,
		Message: "正在校验文件完整性…",
	})
	if info.ChecksumsURL != "" {
		expectedSHA, err := fetchExpectedSHA256(ctx, client, info.ChecksumsURL, info.AssetName)
		if err != nil {
			s.setUpdateProgress(UpdateProgress{Stage: "error", Error: err.Error()})
			return err
		}
		if expectedSHA != "" && !strings.EqualFold(expectedSHA, actualSHA) {
			err := errors.New("更新包 SHA256 校验不匹配，已中止安装")
			s.setUpdateProgress(UpdateProgress{Stage: "error", Error: err.Error()})
			return err
		}
	}

	s.setUpdateProgress(UpdateProgress{
		Stage:   "installing",
		Percent: 100,
		Message: "正在解压并替换应用…",
	})
	if err := installAppBundleFromZip(zipPath, bundlePath); err != nil {
		s.setUpdateProgress(UpdateProgress{Stage: "error", Error: err.Error()})
		return err
	}

	s.setUpdateProgress(UpdateProgress{
		Stage:   "relaunching",
		Percent: 100,
		Message: "更新完成，正在重启应用…",
	})
	if relaunch != nil {
		go func() {
			time.Sleep(500 * time.Millisecond)
			relaunch()
		}()
	}
	return nil
}

func (s *TaskService) tickTasks(now time.Time) {
	s.mu.Lock()
	var (
		due           []Task
		skippedTasks  []Task
		skippedStatus []bool
	)
	for id, t := range s.tasks {
		if t.Status != StatusActive || t.Schedule.Kind == "manual" || s.running[id] {
			continue
		}
		if t.NextRunAt.IsZero() {
			t.NextRunAt = nextRun(t, now)
			s.tasks[id] = t
			skippedTasks = append(skippedTasks, t)
			skippedStatus = append(skippedStatus, false)
			continue
		}
		if !t.NextRunAt.After(now) {
			if now.Sub(t.NextRunAt) > misfireGraceWindow {
				statusChanged := skipMissedRun(&t, now)
				s.tasks[id] = t
				skippedTasks = append(skippedTasks, t)
				skippedStatus = append(skippedStatus, statusChanged)
				continue
			}
			s.running[id] = true
			due = append(due, t)
		}
	}
	s.mu.Unlock()

	if len(skippedTasks) > 0 {
		if err := s.store.SaveTaskStateBatch(context.Background(), skippedTasks, skippedStatus); err != nil {
			log.Printf("save skipped tasks: %v", err)
		}
	}
	if len(due) > 0 || len(skippedTasks) > 0 {
		s.emitStateChange()
	}
	for _, t := range due {
		go s.execute(t, false)
	}
}

// skipMissedRun advances an overdue schedule past now without catching up.
// It returns true when the task status itself changed (and requires SaveTask).
func skipMissedRun(task *Task, now time.Time) bool {
	if task.Schedule.Kind == "once" {
		task.Status = StatusPaused
		task.NextRunAt = time.Time{}
		return true
	}
	task.NextRunAt = nextRun(*task, now)
	return false
}

func (s *TaskService) execute(task Task, manual bool) {
	s.mu.Lock()
	sem := s.sem
	settings := s.settings
	s.mu.Unlock()

	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-s.stopCh:
		s.mu.Lock()
		delete(s.running, task.ID)
		s.mu.Unlock()
		return
	}

	started := time.Now()
	runID := randomID()
	maxRetries := settings.DefaultMaxRetries
	if maxRetries < 1 {
		maxRetries = 3
	}

	execOut := runTaskScript(task, runID, started, settings, s.logsDir)
retryLoop:
	for attempt := 1; execOut.Err != nil && task.OnError == "retry" && attempt < maxRetries; attempt++ {
		select {
		case <-s.stopCh:
			break retryLoop
		case <-time.After(time.Duration(attempt) * time.Second):
		}
		execOut = runTaskScript(task, runID, time.Now(), settings, s.logsDir)
	}

	finished := time.Now()
	run := RunRecord{
		ID:            runID,
		TaskID:        task.ID,
		StartedAt:     started,
		FinishedAt:    finished,
		ExitCode:      execOut.ExitCode,
		StdoutExcerpt: execOut.StdoutExcerpt,
		StderrExcerpt: execOut.StderrExcerpt,
		LogPath:       execOut.LogPath,
		DurationMs:    finished.Sub(started).Milliseconds(),
	}

	var (
		deliveriesToSend []DeliveryRecord
		desktopTitle     string
		desktopBody      string
	)

	s.mu.Lock()
	delete(s.running, task.ID)
	current, ok := s.tasks[task.ID]
	if !ok {
		s.mu.Unlock()
		return
	}
	prevStatus := current.Status
	current.RunCount++
	current.LastRunAt = finished

	if execOut.Err != nil {
		errText := redactSecrets(settings, current.Env, execOut.Err.Error())
		current.LastStatus = "error"
		current.LastError = errText
		current.ConsecutiveErrors++
		run.Status = "error"
		run.Error = errText

		if okNotify, trigger, fp := evaluateNotification(current, parsedOutcome{}, errText, finished); okNotify {
			current.LastNotifiedAt = finished
			current.LastNotifiedFingerprint = fp
			payload := notificationPayload{
				Event:       trigger,
				TaskID:      current.ID,
				TaskName:    current.Name,
				RunID:       runID,
				Status:      "error",
				Summary:     errText,
				Error:       errText,
				ExitCode:    run.ExitCode,
				DurationMs:  run.DurationMs,
				Fingerprint: fp,
				Time:        finished.Format("2006-01-02 15:04:05"),
			}
			deliveriesToSend = buildDeliveries(current, runID, maxRetries, finished, payload)
			desktopTitle = fmt.Sprintf("[%s] %s", triggerLabel(trigger), current.Name)
			desktopBody = errText
		}

		threshold := current.ErrorThreshold
		if threshold <= 0 {
			threshold = 3
		}
		if current.OnError == "pause" && current.ConsecutiveErrors >= threshold {
			current.Status = StatusErrorPaused
			current.NextRunAt = time.Time{}
			if desktopTitle == "" {
				desktopTitle = "任务已暂停（执行错误）"
				desktopBody = fmt.Sprintf("%s: %s", current.Name, errText)
			}
		} else if !manual && current.Status == StatusActive {
			if current.Schedule.Kind == "once" {
				current.Status = StatusCompleted
				current.NextRunAt = time.Time{}
			} else {
				current.NextRunAt = nextRun(current, finished)
			}
		}
	} else {
		outcome := execOut.Outcome
		current.ConsecutiveErrors = 0
		current.LastError = ""
		current.LastStatus = outcome.Status
		current.LastSummary = outcome.Summary
		if outcome.IsProtocol {
			current.LastStateJSON = compactJSON(outcome.State)
			current.LastDataJSON = compactJSON(outcome.Data)
			current.LastFingerprint = strings.TrimSpace(outcome.Fingerprint)
		}
		run.Status = outcome.Status
		run.Summary = outcome.Summary

		if okNotify, trigger, fp := evaluateNotification(current, outcome, "", finished); okNotify {
			current.LastNotifiedAt = finished
			current.LastNotifiedFingerprint = fp
			payload := notificationPayload{
				Event:       trigger,
				TaskID:      current.ID,
				TaskName:    current.Name,
				RunID:       runID,
				Status:      outcome.Status,
				Summary:     outcome.Summary,
				ExitCode:    run.ExitCode,
				DurationMs:  run.DurationMs,
				Fingerprint: fp,
				Time:        finished.Format("2006-01-02 15:04:05"),
				URL:         extractURLFromData(current.LastDataJSON),
			}
			deliveriesToSend = buildDeliveries(current, runID, maxRetries, finished, payload)
			desktopTitle = fmt.Sprintf("[%s] %s", triggerLabel(trigger), current.Name)
			desktopBody = outcome.Summary
			if desktopBody == "" {
				desktopBody = triggerLabel(trigger)
			}
		}
		if outcome.OutputHash != "" {
			current.LastOutputHash = outcome.OutputHash
		}

		if !manual && current.Status == StatusActive {
			if current.Schedule.Kind == "once" {
				if outcome.Status == "matched" {
					current.Status = StatusMatchedStopped
				} else {
					current.Status = StatusCompleted
				}
				current.NextRunAt = time.Time{}
			} else if outcome.Status == "matched" && current.OnMatch == "stop" {
				current.Status = StatusMatchedStopped
				current.NextRunAt = time.Time{}
			} else {
				current.NextRunAt = nextRun(current, finished)
			}
		}
	}

	statusChanged := current.Status != prevStatus
	pruneRuns := current.RunCount > 200 && current.RunCount%20 == 0
	s.tasks[task.ID] = current
	if len(deliveriesToSend) > 0 {
		s.deliveryEpoch++
		s.pendingDeliveries = true
		if s.nextDeliveryAt.IsZero() || finished.Before(s.nextDeliveryAt) {
			s.nextDeliveryAt = finished
		}
	}
	sysNotify := s.settings.SystemNotify
	notifyDesktop := s.notifyDesktop
	s.mu.Unlock()

	ctx := context.Background()
	if err := s.store.RecordRunOutcome(ctx, run, current, statusChanged, deliveriesToSend, pruneRuns); err != nil {
		log.Printf("record run outcome: %v", err)
	} else {
		for _, d := range deliveriesToSend {
			go s.deliverRecord(d)
		}
	}
	if sysNotify && notifyDesktop != nil && desktopTitle != "" {
		notifyDesktop(desktopTitle, desktopBody)
	}
	s.wakeScheduler()
	s.emitStateChange()
}

func buildDeliveries(task Task, runID string, maxRetries int, now time.Time, payload notificationPayload) []DeliveryRecord {
	channels := normalizeChannels(task.NotifyChannels)
	if len(channels) == 0 {
		return nil
	}
	payloadBytes, _ := json.Marshal(payload)
	out := make([]DeliveryRecord, 0, len(channels))
	for _, ch := range channels {
		out = append(out, DeliveryRecord{
			ID:            randomID(),
			RunID:         runID,
			TaskID:        task.ID,
			Channel:       ch,
			Status:        "pending",
			Attempts:      0,
			MaxAttempts:   maxRetries,
			NextAttemptAt: now,
			PayloadJSON:   string(payloadBytes),
			CreatedAt:     now,
			UpdatedAt:     now,
		})
	}
	return out
}

func (s *TaskService) notePendingDelivery(at time.Time) {
	s.mu.Lock()
	s.deliveryEpoch++
	s.pendingDeliveries = true
	if at.IsZero() || s.nextDeliveryAt.IsZero() || at.Before(s.nextDeliveryAt) {
		s.nextDeliveryAt = at
	}
	s.mu.Unlock()
	s.wakeScheduler()
}

func (s *TaskService) refreshPendingDeliveries(ctx context.Context) {
	s.mu.Lock()
	epoch := s.deliveryEpoch
	s.mu.Unlock()

	hasPending, nextAt, err := s.store.NextPendingDelivery(ctx)
	if err != nil {
		return
	}
	s.mu.Lock()
	if s.deliveryEpoch == epoch {
		s.pendingDeliveries = hasPending
		s.nextDeliveryAt = nextAt
	}
	s.mu.Unlock()
}

func (s *TaskService) tickDeliveries(now time.Time) {
	s.mu.Lock()
	if !s.pendingDeliveries || (!s.nextDeliveryAt.IsZero() && s.nextDeliveryAt.After(now)) {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	ctx := context.Background()
	due, err := s.store.ListDueDeliveries(ctx, now)
	if err != nil {
		return
	}
	if len(due) == 0 {
		s.refreshPendingDeliveries(ctx)
		return
	}
	for _, d := range due {
		go s.deliverRecord(d)
	}
}

func (s *TaskService) deliverRecord(d DeliveryRecord) {
	s.mu.Lock()
	if s.deliveryActive[d.ID] {
		s.mu.Unlock()
		return
	}
	s.deliveryActive[d.ID] = true
	settings := s.settings
	tgBase := s.telegramAPIBase
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.deliveryActive, d.ID)
		s.mu.Unlock()
	}()

	var payload notificationPayload
	_ = json.Unmarshal([]byte(d.PayloadJSON), &payload)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	err := sendDelivery(ctx, settings, tgBase, d.Channel, payload)
	cancel()

	now := time.Now()
	d.Attempts++
	d.UpdatedAt = now
	if err == nil {
		d.Status = "sent"
		d.LastError = ""
		d.NextAttemptAt = time.Time{}
	} else {
		d.LastError = redactSecrets(settings, nil, err.Error())
		if d.Attempts >= d.MaxAttempts {
			d.Status = "failed"
			d.NextAttemptAt = time.Time{}
		} else {
			d.Status = "pending"
			backoff := time.Duration(10*(1<<(d.Attempts-1))) * time.Second
			d.NextAttemptAt = now.Add(backoff)
		}
	}
	_ = s.store.SaveDelivery(context.Background(), d)
	if d.Status == "pending" {
		s.notePendingDelivery(d.NextAttemptAt)
	} else {
		s.refreshPendingDeliveries(context.Background())
	}
	s.emitStateChange()
}

func nextRun(task Task, now time.Time) time.Time {
	switch task.Schedule.Kind {
	case "manual":
		return time.Time{}
	case "once":
		if s := strings.TrimSpace(task.Schedule.StartAt); s != "" {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				if t.After(now) {
					return t
				}
				return now
			}
		}
		return now
	case "cron":
		if t, err := nextCronTime(task.Schedule.CronExpr, now); err == nil {
			return t
		}
		return now.Add(time.Minute)
	default: // "interval"
		every := task.Schedule.EverySeconds
		if every < 1 {
			every = 300
		}
		return now.Add(time.Duration(every) * time.Second)
	}
}

func normalizeChannels(channels []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(channels))
	for _, ch := range channels {
		ch = strings.ToLower(strings.TrimSpace(ch))
		if (ch == "telegram" || ch == "bark" || ch == "webhook" || ch == "email") && !seen[ch] {
			seen[ch] = true
			out = append(out, ch)
		}
	}
	return out
}

func randomID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x", b[:])
}
