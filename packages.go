package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxZipFiles      = 256
	maxZipTotalBytes = 64 * 1024 * 1024
	maxReadmeBytes   = 16 * 1024
	maxScriptBytes   = 512 * 1024
)

type manifestSchedule struct {
	Kind         string `json:"kind"`
	EverySeconds int64  `json:"every_seconds,omitempty"`
	CronExpr     string `json:"cron_expr,omitempty"`
	StartAt      string `json:"start_at,omitempty"`
}

type taskManifest struct {
	SchemaVersion       int               `json:"schema_version"`
	Name                string            `json:"name"`
	Description         string            `json:"description,omitempty"`
	Version             string            `json:"version,omitempty"`
	Entry               string            `json:"entry"`
	Runtime             string            `json:"runtime"`
	Interpreter         string            `json:"interpreter,omitempty"`
	Args                []string          `json:"args,omitempty"`
	OutputMode          string            `json:"output_mode,omitempty"`
	TimeoutSeconds      int64             `json:"timeout_seconds"`
	DefaultSchedule     *manifestSchedule `json:"default_schedule,omitempty"`
	DefaultNotifyEvents []string          `json:"default_notify_events,omitempty"`
}

// importSingleTaskFile copies a single script or binary into its own task container directory.
func importSingleTaskFile(dataDir, fileName string, content []byte, defaultTimeout int64) (Task, error) {
	if len(content) == 0 {
		return Task{}, errors.New("文件内容不能为空")
	}
	baseName := sanitizeFileName(filepath.Base(fileName))
	if baseName == "" || baseName == "." {
		baseName = "task.sh"
	}
	name := strings.TrimSuffix(baseName, filepath.Ext(baseName))
	if name == "" {
		name = "未命名任务"
	}
	runtimeName := inferRuntime(baseName, content)
	if defaultTimeout <= 0 {
		defaultTimeout = 60
	}

	id := randomID()
	pkgDir := filepath.Join(dataDir, "tasks", id)
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		return Task{}, err
	}
	scriptPath := filepath.Join(pkgDir, baseName)
	if err := os.WriteFile(scriptPath, content, 0o700); err != nil {
		_ = os.RemoveAll(pkgDir)
		return Task{}, err
	}
	manifest := taskManifest{
		SchemaVersion:  2,
		Name:           name,
		Entry:          baseName,
		Runtime:        runtimeName,
		OutputMode:     OutputModeAuto,
		TimeoutSeconds: defaultTimeout,
		DefaultSchedule: &manifestSchedule{
			Kind:         "interval",
			EverySeconds: 300,
		},
		DefaultNotifyEvents: []string{NotifyEventFailure},
	}
	manifestBytes, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(pkgDir, "manifest.json"), manifestBytes, 0o600); err != nil {
		_ = os.RemoveAll(pkgDir)
		return Task{}, err
	}
	return buildTaskFromManifest(id, pkgDir, scriptPath, false, manifest, ""), nil
}

// createInlineTask creates a new managed Shell or Python script inside the task container directory.
func createInlineTask(dataDir string, input CreateTaskInput, defaultTimeout int64) (Task, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return Task{}, errors.New("任务名称不能为空")
	}
	rt := normalizeRuntime(input.Runtime)
	if rt == RuntimeBinary {
		return createLinkedTask(dataDir, input, defaultTimeout)
	}
	content := input.ScriptContent
	if strings.TrimSpace(content) == "" {
		return Task{}, errors.New("脚本内容不能为空")
	}
	if defaultTimeout <= 0 {
		defaultTimeout = 60
	}

	ext := ".sh"
	if rt == RuntimePython {
		ext = ".py"
	}
	entryName := "run" + ext
	id := randomID()
	pkgDir := filepath.Join(dataDir, "tasks", id)
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		return Task{}, err
	}
	scriptPath := filepath.Join(pkgDir, entryName)
	if err := os.WriteFile(scriptPath, []byte(content), 0o700); err != nil {
		_ = os.RemoveAll(pkgDir)
		return Task{}, err
	}

	sched, err := scheduleFromCreateInput(input)
	if err != nil {
		_ = os.RemoveAll(pkgDir)
		return Task{}, err
	}
	outputMode := normalizeOutputMode(input.OutputMode)
	notifyEvents := defaultNotifyEventsForMode(outputMode)

	manifest := taskManifest{
		SchemaVersion:  2,
		Name:           name,
		Description:    strings.TrimSpace(input.Description),
		Entry:          entryName,
		Runtime:        rt,
		Interpreter:    strings.TrimSpace(input.Interpreter),
		Args:           cleanArgs(input.Args),
		OutputMode:     outputMode,
		TimeoutSeconds: defaultTimeout,
		DefaultSchedule: &manifestSchedule{
			Kind:         sched.Kind,
			EverySeconds: sched.EverySeconds,
			CronExpr:     sched.CronExpr,
			StartAt:      sched.StartAt,
		},
		DefaultNotifyEvents: notifyEvents,
	}
	manifestBytes, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(pkgDir, "manifest.json"), manifestBytes, 0o600); err != nil {
		_ = os.RemoveAll(pkgDir)
		return Task{}, err
	}
	task := buildTaskFromManifest(id, pkgDir, scriptPath, false, manifest, "")
	task.WorkingDir = strings.TrimSpace(input.WorkingDir)
	return task, nil
}

// createLinkedTask creates a task that executes an existing local binary or script path in place.
func createLinkedTask(dataDir string, input CreateTaskInput, defaultTimeout int64) (Task, error) {
	rawPath := strings.TrimSpace(input.BinaryPath)
	if rawPath == "" {
		return Task{}, errors.New("可执行文件路径不能为空")
	}
	if strings.HasPrefix(rawPath, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			rawPath = filepath.Join(home, rawPath[2:])
		}
	}
	absPath, err := filepath.Abs(rawPath)
	if err != nil {
		return Task{}, fmt.Errorf("无效路径: %w", err)
	}
	fi, err := os.Stat(absPath)
	if err != nil {
		return Task{}, fmt.Errorf("找不到文件: %s", absPath)
	}
	if fi.IsDir() {
		return Task{}, errors.New("目标路径是目录，请选择可执行文件或脚本")
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
	}
	rt := normalizeRuntime(input.Runtime)
	if input.Runtime == "" {
		head, _ := readFileHead(absPath, 512)
		rt = inferRuntime(filepath.Base(absPath), head)
	}
	sched, err := scheduleFromCreateInput(input)
	if err != nil {
		return Task{}, err
	}
	if defaultTimeout <= 0 {
		defaultTimeout = 60
	}
	outputMode := normalizeOutputMode(input.OutputMode)

	id := randomID()
	pkgDir := filepath.Join(dataDir, "tasks", id)
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		return Task{}, err
	}
	manifest := taskManifest{
		SchemaVersion:  2,
		Name:           name,
		Description:    strings.TrimSpace(input.Description),
		Entry:          filepath.Base(absPath),
		Runtime:        rt,
		Interpreter:    strings.TrimSpace(input.Interpreter),
		Args:           cleanArgs(input.Args),
		OutputMode:     outputMode,
		TimeoutSeconds: defaultTimeout,
		DefaultSchedule: &manifestSchedule{
			Kind:         sched.Kind,
			EverySeconds: sched.EverySeconds,
			CronExpr:     sched.CronExpr,
			StartAt:      sched.StartAt,
		},
		DefaultNotifyEvents: defaultNotifyEventsForMode(outputMode),
	}
	task := buildTaskFromManifest(id, pkgDir, absPath, true, manifest, "")
	task.WorkingDir = strings.TrimSpace(input.WorkingDir)
	return task, nil
}

func scheduleFromCreateInput(input CreateTaskInput) (Schedule, error) {
	kind := strings.TrimSpace(input.ScheduleKind)
	if kind == "" {
		kind = "interval"
	}
	switch kind {
	case "manual":
		return Schedule{Kind: "manual", EverySeconds: 300}, nil
	case "interval":
		every := input.EverySeconds
		if every < 1 {
			every = 300
		}
		return Schedule{Kind: "interval", EverySeconds: every}, nil
	case "cron":
		expr := strings.TrimSpace(input.CronExpr)
		if _, err := parseCron(expr); err != nil {
			return Schedule{}, err
		}
		return Schedule{Kind: "cron", CronExpr: expr, EverySeconds: 300}, nil
	case "once":
		startAt := strings.TrimSpace(input.StartAt)
		if startAt != "" {
			if _, err := time.Parse(time.RFC3339, startAt); err != nil {
				return Schedule{}, errors.New("单次执行时间格式无效")
			}
		}
		return Schedule{Kind: "once", StartAt: startAt, EverySeconds: 300}, nil
	default:
		return Schedule{}, errors.New("无效的调度类型")
	}
}

func defaultNotifyEventsForMode(mode string) []string {
	if mode == OutputModeProtocol {
		return []string{NotifyEventMatched, NotifyEventFailure}
	}
	return []string{NotifyEventFailure}
}

// importTaskZip validates and extracts a zip task package (including legacy Event Monitor packs).
func importTaskZip(dataDir string, zipBytes []byte, defaultTimeout int64) (Task, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return Task{}, fmt.Errorf("无法解压 zip 文件: %w", err)
	}
	if len(zr.File) == 0 {
		return Task{}, errors.New("zip 文件为空")
	}
	if len(zr.File) > maxZipFiles {
		return Task{}, fmt.Errorf("zip 文件包含过多条目（超过 %d 个）", maxZipFiles)
	}

	prefix := detectCommonZipRoot(zr.File)
	id := randomID()
	pkgDir := filepath.Join(dataDir, "tasks", id)
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		return Task{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(pkgDir)
		}
	}()

	var totalBytes int64
	for _, f := range zr.File {
		name := filepath.ToSlash(f.Name)
		if strings.HasPrefix(name, "__MACOSX/") || strings.HasSuffix(name, "/.DS_Store") || name == ".DS_Store" {
			continue
		}
		if prefix != "" {
			name = strings.TrimPrefix(name, prefix)
		}
		name = strings.TrimPrefix(name, "/")
		if name == "" {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return Task{}, fmt.Errorf("任务包不允许包含符号链接: %s", name)
		}
		dest, err := safeJoin(pkgDir, name)
		if err != nil {
			return Task{}, fmt.Errorf("任务包包含非法路径: %s", name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0o700); err != nil {
				return Task{}, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return Task{}, err
		}
		rc, err := f.Open()
		if err != nil {
			return Task{}, err
		}
		limited := io.LimitReader(rc, maxZipTotalBytes-totalBytes+1)
		data, readErr := io.ReadAll(limited)
		_ = rc.Close()
		if readErr != nil {
			return Task{}, readErr
		}
		totalBytes += int64(len(data))
		if totalBytes > maxZipTotalBytes {
			return Task{}, errors.New("任务包解压后超过体积上限（64MB）")
		}
		perm := os.FileMode(0o600)
		if f.Mode()&0o111 != 0 {
			perm = 0o700
		}
		if err := os.WriteFile(dest, data, perm); err != nil {
			return Task{}, err
		}
	}

	task, err := loadAndValidatePackageDir(id, pkgDir, defaultTimeout)
	if err != nil {
		return Task{}, err
	}
	cleanup = false
	return task, nil
}

// importTaskDirectory copies a local task directory into the application's tasks folder.
func importTaskDirectory(dataDir, srcDir string, defaultTimeout int64) (Task, error) {
	info, err := os.Stat(srcDir)
	if err != nil || !info.IsDir() {
		return Task{}, errors.New("选择的路径不是有效目录")
	}

	id := randomID()
	pkgDir := filepath.Join(dataDir, "tasks", id)
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		return Task{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(pkgDir)
		}
	}()

	fileCount := 0
	var totalBytes int64
	err = filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == srcDir {
			return nil
		}
		base := d.Name()
		if base == ".DS_Store" || base == ".git" || base == "__pycache__" || base == "node_modules" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		dest, err := safeJoin(pkgDir, rel)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(dest, 0o700)
		}
		fileCount++
		if fileCount > maxZipFiles {
			return fmt.Errorf("目录文件数超过上限（%d 个）", maxZipFiles)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		totalBytes += int64(len(data))
		if totalBytes > maxZipTotalBytes {
			return errors.New("目录体积超过上限（64MB）")
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		perm := os.FileMode(0o600)
		if fi, e := d.Info(); e == nil && fi.Mode()&0o111 != 0 {
			perm = 0o700
		}
		return os.WriteFile(dest, data, perm)
	})
	if err != nil {
		return Task{}, err
	}

	if _, err := os.Stat(filepath.Join(pkgDir, "manifest.json")); os.IsNotExist(err) {
		entry := findFallbackEntry(pkgDir)
		if entry == "" {
			return Task{}, errors.New("目录中缺少 manifest.json，也未找到入口脚本")
		}
		raw, _ := readFileHead(filepath.Join(pkgDir, entry), 512)
		m := taskManifest{
			SchemaVersion:  2,
			Name:           filepath.Base(srcDir),
			Entry:          entry,
			Runtime:        inferRuntime(entry, raw),
			OutputMode:     OutputModeAuto,
			TimeoutSeconds: maxInt64(defaultTimeout, 60),
			DefaultSchedule: &manifestSchedule{
				Kind:         "interval",
				EverySeconds: 300,
			},
			DefaultNotifyEvents: []string{NotifyEventFailure},
		}
		mb, _ := json.MarshalIndent(m, "", "  ")
		if err := os.WriteFile(filepath.Join(pkgDir, "manifest.json"), mb, 0o600); err != nil {
			return Task{}, err
		}
	}

	task, err := loadAndValidatePackageDir(id, pkgDir, defaultTimeout)
	if err != nil {
		return Task{}, err
	}
	cleanup = false
	return task, nil
}

// readTaskScript returns the editable text content of a Shell or Python task script.
func readTaskScript(task Task) (string, error) {
	if normalizeRuntime(task.Runtime) == RuntimeBinary {
		return "", errors.New("二进制文件不支持直接文本编辑")
	}
	if strings.TrimSpace(task.ScriptPath) == "" {
		return "", errors.New("任务脚本路径为空")
	}
	fi, err := os.Stat(task.ScriptPath)
	if err != nil {
		return "", fmt.Errorf("无法读取脚本: %w", err)
	}
	if fi.Size() > maxScriptBytes {
		return "", errors.New("脚本文件超过 512KB，请使用外部编辑器打开目录编辑")
	}
	data, err := os.ReadFile(task.ScriptPath)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// saveTaskScript writes updated content back to a Shell or Python task script.
func saveTaskScript(task Task, content string) error {
	if normalizeRuntime(task.Runtime) == RuntimeBinary {
		return errors.New("二进制文件不支持直接文本编辑")
	}
	if strings.TrimSpace(task.ScriptPath) == "" {
		return errors.New("任务脚本路径为空")
	}
	if len(content) > maxScriptBytes {
		return errors.New("脚本内容超过 512KB 上限")
	}
	return os.WriteFile(task.ScriptPath, []byte(content), 0o700)
}

// exportTaskZip packages a task directory into a clean zip without secrets or virtualenv folders.
func exportTaskZip(task Task) (ExportResult, error) {
	if task.ExternalPath {
		return ExportResult{}, errors.New("关联本机路径的任务不支持打包导出")
	}
	pkgDir := task.PackageDir
	if pkgDir == "" && task.ScriptPath != "" {
		pkgDir = filepath.Dir(task.ScriptPath)
	}
	if pkgDir == "" {
		return ExportResult{}, errors.New("任务目录不存在")
	}
	if _, err := os.Stat(pkgDir); err != nil {
		return ExportResult{}, errors.New("无法访问任务目录")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	rootName := sanitizeFileName(task.Name)
	if rootName == "" {
		rootName = task.ID
	}

	err := filepath.WalkDir(pkgDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == pkgDir {
			return nil
		}
		base := d.Name()
		if base == ".DS_Store" || base == ".venv" || base == "venv" || base == "__pycache__" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(pkgDir, path)
		if err != nil {
			return err
		}
		zipPath := filepath.ToSlash(filepath.Join(rootName, rel))
		if d.IsDir() {
			_, err := zw.Create(zipPath + "/")
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hdr := &zip.FileHeader{
			Name:     zipPath,
			Method:   zip.Deflate,
			Modified: time.Now(),
		}
		if fi, e := d.Info(); e == nil {
			hdr.SetMode(fi.Mode())
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err != nil {
		_ = zw.Close()
		return ExportResult{}, err
	}
	if err := zw.Close(); err != nil {
		return ExportResult{}, err
	}
	return ExportResult{
		FileName:      rootName + ".zip",
		ContentBase64: base64.StdEncoding.EncodeToString(buf.Bytes()),
	}, nil
}

func loadAndValidatePackageDir(id, pkgDir string, defaultTimeout int64) (Task, error) {
	manifestPath := filepath.Join(pkgDir, "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return Task{}, errors.New("任务包缺少 manifest.json")
	}
	var m taskManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Task{}, fmt.Errorf("manifest.json 格式无效: %w", err)
	}
	m.Entry = strings.TrimSpace(m.Entry)
	m.Name = strings.TrimSpace(m.Name)
	m.Runtime = strings.TrimSpace(m.Runtime)
	if m.Entry == "" {
		return Task{}, errors.New("manifest.json 缺少 entry 字段")
	}
	if m.Runtime != "" {
		rtLower := strings.ToLower(m.Runtime)
		if rtLower != RuntimeShell && rtLower != RuntimePython && rtLower != RuntimeBinary && rtLower != "executable" {
			return Task{}, errors.New("manifest.json 的 runtime 必须是 shell、python 或 binary")
		}
		m.Runtime = normalizeRuntime(m.Runtime)
	}
	entryPath, err := safeJoin(pkgDir, m.Entry)
	if err != nil {
		return Task{}, errors.New("entry 路径超出任务包目录")
	}
	fi, err := os.Stat(entryPath)
	if err != nil || fi.IsDir() {
		return Task{}, fmt.Errorf("任务包找不到入口文件 %s", m.Entry)
	}
	if err := os.Chmod(entryPath, 0o700); err != nil {
		return Task{}, err
	}
	if m.Name == "" {
		m.Name = strings.TrimSuffix(filepath.Base(m.Entry), filepath.Ext(m.Entry))
	}
	if m.Runtime == "" {
		head, _ := readFileHead(entryPath, 512)
		m.Runtime = inferRuntime(filepath.Base(m.Entry), head)
	}
	if m.TimeoutSeconds <= 0 {
		m.TimeoutSeconds = maxInt64(defaultTimeout, 60)
	}
	// Legacy Event Monitor v1 packages expect structured JSON protocol.
	if m.OutputMode == "" {
		if m.SchemaVersion == 1 {
			m.OutputMode = OutputModeProtocol
		} else {
			m.OutputMode = OutputModeAuto
		}
	}
	readme := readOptionalReadme(pkgDir)
	return buildTaskFromManifest(id, pkgDir, entryPath, false, m, readme), nil
}

func buildTaskFromManifest(id, pkgDir, scriptPath string, externalPath bool, m taskManifest, readme string) Task {
	sched := Schedule{Kind: "interval", EverySeconds: 300}
	if m.DefaultSchedule != nil {
		switch m.DefaultSchedule.Kind {
		case "once", "interval", "cron", "manual":
			sched.Kind = m.DefaultSchedule.Kind
		}
		if m.DefaultSchedule.EverySeconds >= 1 {
			sched.EverySeconds = m.DefaultSchedule.EverySeconds
		}
		sched.CronExpr = strings.TrimSpace(m.DefaultSchedule.CronExpr)
		sched.StartAt = strings.TrimSpace(m.DefaultSchedule.StartAt)
	}
	outputMode := normalizeOutputMode(m.OutputMode)
	notifyEvents := normalizeNotifyEvents(m.DefaultNotifyEvents, defaultNotifyEventsForMode(outputMode))

	return Task{
		ID:                    id,
		Name:                  m.Name,
		Description:           m.Description,
		Version:               m.Version,
		FileName:              filepath.Base(m.Entry),
		PackageDir:            pkgDir,
		ScriptPath:            scriptPath,
		ExternalPath:          externalPath,
		Runtime:               normalizeRuntime(m.Runtime),
		Interpreter:           strings.TrimSpace(m.Interpreter),
		Args:                  cleanArgs(m.Args),
		Env:                   []EnvVar{},
		WorkingDir:            "",
		OutputMode:            outputMode,
		Status:                StatusPaused,
		Schedule:              sched,
		OnMatch:               "stop",
		OnError:               "continue",
		ErrorThreshold:        3,
		TimeoutSecond:         m.TimeoutSeconds,
		NotifyChannels:        []string{},
		NotifyEvents:          notifyEvents,
		NotifyPolicy:          "first_match",
		NotifyCooldownSeconds: 0,
		ConfigJSON:            "{}",
		Readme:                readme,
		CreatedAt:             time.Now(),
		LastStateJSON:         "{}",
		LastDataJSON:          "{}",
	}
}

func inferRuntime(fileName string, content []byte) string {
	ext := strings.ToLower(filepath.Ext(fileName))
	switch ext {
	case ".py", ".pyw":
		return RuntimePython
	case ".sh", ".zsh", ".bash", ".command":
		return RuntimeShell
	}
	if len(content) >= 2 && content[0] == '#' && content[1] == '!' {
		line := string(content)
		if idx := strings.IndexByte(line, '\n'); idx >= 0 {
			line = line[:idx]
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "python") {
			return RuntimePython
		}
		if strings.Contains(lower, "sh") || strings.Contains(lower, "zsh") || strings.Contains(lower, "bash") {
			return RuntimeShell
		}
		return RuntimeBinary
	}
	if isBinaryMagic(content) {
		return RuntimeBinary
	}
	return RuntimeShell
}

func isBinaryMagic(content []byte) bool {
	if len(content) < 4 {
		return false
	}
	// ELF
	if content[0] == 0x7f && content[1] == 'E' && content[2] == 'L' && content[3] == 'F' {
		return true
	}
	// Mach-O (32/64-bit, big/little endian, universal fat)
	b0, b1, b2, b3 := content[0], content[1], content[2], content[3]
	if (b0 == 0xcf && b1 == 0xfa && b2 == 0xed && b3 == 0xfe) ||
		(b0 == 0xce && b1 == 0xfa && b2 == 0xed && b3 == 0xfe) ||
		(b0 == 0xfe && b1 == 0xed && b2 == 0xfa && b3 == 0xcf) ||
		(b0 == 0xfe && b1 == 0xed && b2 == 0xfa && b3 == 0xce) ||
		(b0 == 0xca && b1 == 0xfe && b2 == 0xba && b3 == 0xbe) {
		return true
	}
	// Null byte in first 512 bytes indicates binary data.
	limit := len(content)
	if limit > 512 {
		limit = 512
	}
	return bytes.IndexByte(content[:limit], 0) >= 0
}

func readFileHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	readN, err := f.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:readN], nil
}

func detectCommonZipRoot(files []*zip.File) string {
	var root string
	for _, f := range files {
		name := strings.TrimPrefix(filepath.ToSlash(f.Name), "/")
		if name == "" || strings.HasPrefix(name, "__MACOSX/") || name == ".DS_Store" {
			continue
		}
		slash := strings.IndexByte(name, '/')
		if slash <= 0 {
			return ""
		}
		candidate := name[:slash+1]
		if root == "" {
			root = candidate
		} else if root != candidate {
			return ""
		}
	}
	return root
}

func safeJoin(root, rel string) (string, error) {
	cleanRel := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return "", errors.New("path escapes root")
	}
	joined := filepath.Join(root, cleanRel)
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	absJoined, err := filepath.Abs(joined)
	if err != nil {
		return "", err
	}
	if absJoined != absRoot && !strings.HasPrefix(absJoined, absRoot+string(os.PathSeparator)) {
		return "", errors.New("path escapes root")
	}
	return absJoined, nil
}

func findFallbackEntry(dir string) string {
	candidates := []string{"run.sh", "run.py", "main.py", "main.sh", "monitor", "monitor.sh", "monitor.py"}
	for _, name := range candidates {
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && !fi.IsDir() {
			return name
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext == ".sh" || ext == ".py" || ext == ".zsh" || ext == ".bash" {
			return entry.Name()
		}
	}
	return ""
}

func readOptionalReadme(pkgDir string) string {
	for _, name := range []string{"README.md", "readme.md", "README.txt"} {
		data, err := os.ReadFile(filepath.Join(pkgDir, name))
		if err == nil {
			if len(data) > maxReadmeBytes {
				data = data[:maxReadmeBytes]
			}
			return strings.TrimSpace(string(data))
		}
	}
	return ""
}

func sanitizeFileName(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		case r < 32:
		default:
			b.WriteRune(r)
		}
	}
	return strings.Trim(b.String(), ". ")
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
