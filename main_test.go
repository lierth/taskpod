package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCronParsingAndNext(t *testing.T) {
	base := time.Date(2026, 6, 15, 8, 30, 15, 0, time.Local) // Monday

	next, err := nextCronTime("0 9 * * *", base)
	if err != nil {
		t.Fatalf("parse daily cron: %v", err)
	}
	want := time.Date(2026, 6, 15, 9, 0, 0, 0, time.Local)
	if !next.Equal(want) {
		t.Fatalf("expected %v, got %v", want, next)
	}

	next, err = nextCronTime("*/15 * * * *", base)
	if err != nil {
		t.Fatalf("parse step cron: %v", err)
	}
	want = time.Date(2026, 6, 15, 8, 45, 0, 0, time.Local)
	if !next.Equal(want) {
		t.Fatalf("expected %v, got %v", want, next)
	}

	// Weekly Monday 08:00 should jump to next Monday.
	next, err = nextCronTime("0 8 * * mon", base)
	if err != nil {
		t.Fatalf("parse dow name cron: %v", err)
	}
	want = time.Date(2026, 6, 22, 8, 0, 0, 0, time.Local)
	if !next.Equal(want) {
		t.Fatalf("expected %v, got %v", want, next)
	}

	// Macro @hourly
	previews, err := previewCronTimes("@hourly", base, 3)
	if err != nil || len(previews) != 3 {
		t.Fatalf("expected 3 previews, got %v err=%v", previews, err)
	}

	if _, err := parseCron("invalid cron"); err == nil {
		t.Fatal("expected error for invalid cron")
	}
}

func TestNextRunHonorsAllScheduleKinds(t *testing.T) {
	now := time.Now()
	run := nextRun(Task{Schedule: Schedule{Kind: "interval", EverySeconds: 5}}, now)
	if run.Before(now.Add(4*time.Second)) || run.After(now.Add(6*time.Second)) {
		t.Fatalf("next run %v is outside expected interval", run)
	}

	future := now.Add(2 * time.Minute).UTC().Truncate(time.Second)
	onceRun := nextRun(Task{Schedule: Schedule{Kind: "once", StartAt: future.Format(time.RFC3339)}}, now)
	if !onceRun.Equal(future) {
		t.Fatalf("expected %v, got %v", future, onceRun)
	}

	manualRun := nextRun(Task{Schedule: Schedule{Kind: "manual"}}, now)
	if !manualRun.IsZero() {
		t.Fatalf("manual schedule should have zero nextRun, got %v", manualRun)
	}

	cronRun := nextRun(Task{Schedule: Schedule{Kind: "cron", CronExpr: "*/5 * * * *"}}, now)
	if !cronRun.After(now) {
		t.Fatalf("cron nextRun should be in the future, got %v", cronRun)
	}
}

func TestRedactSecretsIncludesTaskEnvAndWebhook(t *testing.T) {
	cfg := defaultAppSettings()
	cfg.TelegramBotToken = "123456:SUPER_SECRET_TG_TOKEN"
	cfg.BarkKey = "MY_SECRET_BARK_KEY"
	cfg.ProxyPassword = "PROXY_PASS_999"
	cfg.WebhookSecret = "WH_SECRET_888"
	cfg.EmailPassword = "SMTP_PASS_777"

	taskEnv := []EnvVar{
		{Key: "API_TOKEN", Value: "TASK_SECRET_TOKEN", Secret: true},
		{Key: "PUBLIC_FLAG", Value: "visible_value", Secret: false},
	}

	redacted := redactSecrets(cfg, taskEnv, "tg=123456:SUPER_SECRET_TG_TOKEN bark=MY_SECRET_BARK_KEY proxy=PROXY_PASS_999 wh=WH_SECRET_888 smtp=SMTP_PASS_777 task=TASK_SECRET_TOKEN pub=visible_value")
	for _, secret := range []string{"SUPER_SECRET_TG_TOKEN", "MY_SECRET_BARK_KEY", "PROXY_PASS_999", "WH_SECRET_888", "SMTP_PASS_777", "TASK_SECRET_TOKEN"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("secret %q leaked in %q", secret, redacted)
		}
	}
	if !strings.Contains(redacted, "visible_value") {
		t.Fatalf("non-secret env value was unexpectedly redacted: %q", redacted)
	}
}

func TestInferRuntimeDetectsShellPythonAndBinary(t *testing.T) {
	if got := inferRuntime("backup.py", []byte("print('hi')")); got != RuntimePython {
		t.Fatalf("expected python, got %s", got)
	}
	if got := inferRuntime("job", []byte("#!/usr/bin/env python3\nprint('ok')\n")); got != RuntimePython {
		t.Fatalf("expected python from shebang, got %s", got)
	}
	if got := inferRuntime("deploy.sh", []byte("echo ok")); got != RuntimeShell {
		t.Fatalf("expected shell, got %s", got)
	}
	if got := inferRuntime("mybin", []byte{0xcf, 0xfa, 0xed, 0xfe, 0x00, 0x00}); got != RuntimeBinary {
		t.Fatalf("expected binary for Mach-O magic, got %s", got)
	}
	if got := inferRuntime("elfbin", []byte{0x7f, 'E', 'L', 'F', 0x02}); got != RuntimeBinary {
		t.Fatalf("expected binary for ELF magic, got %s", got)
	}
}

func TestCreateAndRunShellPythonAndBinaryTasks(t *testing.T) {
	dir := t.TempDir()
	svc, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("init service: %v", err)
	}
	defer svc.Shutdown()

	// 1. Inline Shell task (plain output + args + env)
	shellTask, err := svc.CreateTask(CreateTaskInput{
		Name:          "Shell Echo",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho \"hello $1 $CUSTOM_VAR\"\n",
		Args:          []string{"world"},
		OutputMode:    OutputModeAuto,
		ScheduleKind:  "manual",
	})
	if err != nil {
		t.Fatalf("create shell task: %v", err)
	}
	shellTask, err = svc.UpdateTaskSettings(shellTask.ID, TaskSettings{
		Name:           shellTask.Name,
		Runtime:        RuntimeShell,
		Args:           []string{"world"},
		Env:            []EnvVar{{Key: "CUSTOM_VAR", Value: "taskpod", Secret: false}},
		OutputMode:     OutputModeAuto,
		Kind:           "manual",
		EverySeconds:   300,
		OnMatch:        "stop",
		OnError:        "continue",
		ErrorThreshold: 3,
		TimeoutSecond:  10,
		NotifyEvents:   []string{NotifyEventFailure},
		NotifyPolicy:   "first_match",
		ConfigJSON:     "{}",
	})
	if err != nil {
		t.Fatalf("update shell task: %v", err)
	}
	res, err := svc.TestTask(shellTask.ID, "")
	if err != nil {
		t.Fatalf("test shell task: %v", err)
	}
	if res.Status != "success" || res.Summary != "hello world taskpod" {
		t.Fatalf("unexpected shell test result: %+v", res)
	}

	// Edit script inline and verify updated output
	if err := svc.SaveTaskScript(shellTask.ID, "#!/bin/sh\necho \"updated $1\"\n"); err != nil {
		t.Fatalf("save script: %v", err)
	}
	src, err := svc.GetTaskScript(shellTask.ID)
	if err != nil || !strings.Contains(src, "updated") {
		t.Fatalf("unexpected script content: %q err=%v", src, err)
	}
	res2, err := svc.TestTask(shellTask.ID, "")
	if err != nil || res2.Summary != "updated world" {
		t.Fatalf("unexpected updated shell result: %+v err=%v", res2, err)
	}

	// 2. Inline Python task (if python3 is available)
	if _, lookErr := exec.LookPath("python3"); lookErr == nil {
		pyTask, err := svc.CreateTask(CreateTaskInput{
			Name:          "Python Calc",
			Runtime:       RuntimePython,
			ScriptContent: "import sys\nprint(f'py:{sys.argv[1]}')\n",
			Args:          []string{"42"},
			OutputMode:    OutputModePlain,
			ScheduleKind:  "cron",
			CronExpr:      "0 9 * * *",
		})
		if err != nil {
			t.Fatalf("create python task: %v", err)
		}
		pyRes, err := svc.TestTask(pyTask.ID, "")
		if err != nil {
			t.Fatalf("test python task: %v", err)
		}
		if pyRes.Status != "success" || pyRes.Summary != "py:42" {
			t.Fatalf("unexpected python test result: %+v", pyRes)
		}
	}

	// 3. Linked local binary task (/bin/echo)
	if _, statErr := os.Stat("/bin/echo"); statErr == nil {
		binTask, err := svc.CreateTask(CreateTaskInput{
			Name:         "Local Echo Binary",
			Runtime:      RuntimeBinary,
			BinaryPath:   "/bin/echo",
			Args:         []string{"from-binary"},
			OutputMode:   OutputModePlain,
			ScheduleKind: "manual",
		})
		if err != nil {
			t.Fatalf("create binary task: %v", err)
		}
		if !binTask.ExternalPath {
			t.Fatal("expected ExternalPath=true for linked binary")
		}
		binRes, err := svc.TestTask(binTask.ID, "")
		if err != nil {
			t.Fatalf("test binary task: %v", err)
		}
		if binRes.Status != "success" || binRes.Summary != "from-binary" {
			t.Fatalf("unexpected binary result: %+v", binRes)
		}
	}
}

func TestLegacyEventMonitorZipCompatibilityAndNotifications(t *testing.T) {
	dir := t.TempDir()
	svc, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("init service: %v", err)
	}
	defer svc.Shutdown()

	var tgCalls, barkCalls, webhookCalls atomic.Int32
	var lastWebhookEvent atomic.Value
	var lastWebhookSecret atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/sendMessage"):
			tgCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/push"):
			barkCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
		case strings.HasSuffix(r.URL.Path, "/webhook"):
			webhookCalls.Add(1)
			lastWebhookSecret.Store(r.Header.Get("X-TaskPod-Secret"))
			var payload notificationPayload
			_ = json.NewDecoder(r.Body).Decode(&payload)
			lastWebhookEvent.Store(payload.Event)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc.telegramAPIBase = srv.URL
	cfg := svc.GetSettings()
	cfg.ProxyMode = "off"
	cfg.TelegramBotToken = "test-bot-token"
	cfg.TelegramChatID = "12345"
	cfg.BarkServerURL = srv.URL
	cfg.BarkKey = "test-bark-key"
	cfg.WebhookURL = srv.URL + "/webhook"
	cfg.WebhookSecret = "super-webhook-secret"
	if _, err := svc.UpdateSettings(cfg); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	// Build a legacy schema_version=1 Event Monitor zip package with runtime="executable".
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	manifest := `{"schema_version":1,"name":"Legacy Monitor","entry":"monitor","runtime":"executable","timeout_seconds":10,"default_schedule":{"kind":"interval","every_seconds":60}}`
	w1, _ := zw.Create("legacy/manifest.json")
	_, _ = w1.Write([]byte(manifest))
	w2, _ := zw.Create("legacy/monitor")
	_, _ = w2.Write([]byte("#!/bin/sh\necho '{\"status\":\"matched\",\"summary\":\"库存已到\",\"fingerprint\":\"item-1\",\"data\":{\"url\":\"https://example.com\"}}'\n"))
	_ = zw.Close()

	task, err := svc.ImportTaskFile("legacy.zip", base64.StdEncoding.EncodeToString(zipBuf.Bytes()))
	if err != nil {
		t.Fatalf("import legacy zip: %v", err)
	}
	if task.Runtime != RuntimeBinary {
		t.Fatalf("expected legacy executable runtime to normalize to binary, got %s", task.Runtime)
	}
	if task.OutputMode != OutputModeProtocol {
		t.Fatalf("expected legacy v1 package outputMode=protocol, got %s", task.OutputMode)
	}

	task, err = svc.UpdateTaskSettings(task.ID, TaskSettings{
		Name:           task.Name,
		Runtime:        task.Runtime,
		OutputMode:     task.OutputMode,
		Kind:           "interval",
		EverySeconds:   60,
		OnMatch:        "stop",
		OnError:        "continue",
		ErrorThreshold: 3,
		TimeoutSecond:  10,
		NotifyChannels: []string{"telegram", "bark", "webhook"},
		NotifyEvents:   []string{NotifyEventMatched, NotifyEventFailure},
		NotifyPolicy:   "first_match",
		ConfigJSON:     "{}",
	})
	if err != nil {
		t.Fatalf("update legacy task: %v", err)
	}

	if err := svc.RunTaskNow(task.ID); err != nil {
		t.Fatalf("run task: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if tgCalls.Load() >= 1 && barkCalls.Load() >= 1 && webhookCalls.Load() >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if tgCalls.Load() != 1 || barkCalls.Load() != 1 || webhookCalls.Load() != 1 {
		t.Fatalf("expected 1 delivery each, got tg=%d bark=%d webhook=%d", tgCalls.Load(), barkCalls.Load(), webhookCalls.Load())
	}
	if got := lastWebhookSecret.Load(); got != "super-webhook-secret" {
		t.Fatalf("expected webhook secret header, got %v", got)
	}
	if got := lastWebhookEvent.Load(); got != NotifyEventMatched {
		t.Fatalf("expected webhook event matched, got %v", got)
	}
}

func TestFailureAndOutputChangeNotifications(t *testing.T) {
	now := time.Now()
	task := Task{
		ID:             "t1",
		Name:           "Backup",
		NotifyChannels: []string{"webhook"},
		NotifyEvents:   []string{NotifyEventFailure, NotifyEventOutputChange},
		LastOutputHash: "hash-v1",
	}

	// Failure event fires when failure trigger is enabled
	ok, trigger, _ := evaluateNotification(task, parsedOutcome{}, "退出码 1", now)
	if !ok || trigger != NotifyEventFailure {
		t.Fatalf("expected failure trigger, got ok=%v trigger=%q", ok, trigger)
	}

	// Unchanged output should not notify
	ok, _, _ = evaluateNotification(task, parsedOutcome{Status: "success", OutputHash: "hash-v1"}, "", now)
	if ok {
		t.Fatal("unchanged output should not notify")
	}

	// Changed output should notify with output_change
	ok, trigger, _ = evaluateNotification(task, parsedOutcome{Status: "success", OutputHash: "hash-v2"}, "", now)
	if !ok || trigger != NotifyEventOutputChange {
		t.Fatalf("expected output_change trigger, got ok=%v trigger=%q", ok, trigger)
	}

	// Cooldown blocks subsequent trigger
	task.LastNotifiedAt = now
	task.NotifyCooldownSeconds = 60
	ok, _, _ = evaluateNotification(task, parsedOutcome{Status: "success", OutputHash: "hash-v3"}, "", now.Add(10*time.Second))
	if ok {
		t.Fatal("cooldown should suppress notification")
	}
}

func TestArchiveDeleteAndPersistenceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	svc, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("init service: %v", err)
	}
	task, err := svc.CreateTask(CreateTaskInput{
		Name:          "Persist Me",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho persisted\n",
		ScheduleKind:  "cron",
		CronExpr:      "0 9 * * *",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := svc.SetTaskActive(task.ID, true); err != nil {
		t.Fatalf("activate task: %v", err)
	}
	svc.Shutdown()

	// Re-open store and verify task & cron schedule survived.
	svc2, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("reopen service: %v", err)
	}
	defer svc2.Shutdown()

	reloaded, err := svc2.GetTask(task.ID)
	if err != nil {
		t.Fatalf("get reloaded task: %v", err)
	}
	if reloaded.Schedule.Kind != "cron" || reloaded.Schedule.CronExpr != "0 9 * * *" || reloaded.Status != StatusActive {
		t.Fatalf("unexpected reloaded task: %+v", reloaded)
	}

	// Cannot delete before archiving.
	if err := svc2.DeleteTask(task.ID); err == nil {
		t.Fatal("expected error deleting non-archived task")
	}
	if _, err := svc2.ArchiveTask(task.ID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if err := svc2.DeleteTask(task.ID); err != nil {
		t.Fatalf("delete archived task: %v", err)
	}
	if _, err := os.Stat(reloaded.PackageDir); !os.IsNotExist(err) {
		t.Fatalf("expected package dir removed, err=%v", err)
	}
}

func TestCompareSemverAndSelectMacOSZipAsset(t *testing.T) {
	if compareSemver("1.0.0", "1.1.0") >= 0 {
		t.Fatal("1.0.0 should be < 1.1.0")
	}
	if compareSemver("1.2.0-rc.1", "1.2.0") >= 0 {
		t.Fatal("prerelease should be < release")
	}
	assets := []githubAsset{
		{Name: "taskpod-1.1.0-arm64.dmg"},
		{Name: "taskpod-1.1.0-arm64.zip", BrowserDownloadURL: "https://example.com/arm64.zip"},
		{Name: "taskpod-1.1.0-amd64.zip", BrowserDownloadURL: "https://example.com/amd64.zip"},
		{Name: "SHA256SUMS.txt", BrowserDownloadURL: "https://example.com/SHA256SUMS.txt"},
	}
	zipAsset, sumsAsset := selectMacOSZipAsset(assets, "arm64")
	if zipAsset == nil || zipAsset.Name != "taskpod-1.1.0-arm64.zip" {
		t.Fatalf("expected arm64 zip, got %+v", zipAsset)
	}
	if sumsAsset == nil || sumsAsset.Name != "SHA256SUMS.txt" {
		t.Fatalf("expected SHA256SUMS.txt, got %+v", sumsAsset)
	}
}

func TestCheckForUpdateAgainstMockGitHub(t *testing.T) {
	dir := t.TempDir()
	svc, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("init service: %v", err)
	}
	defer svc.Shutdown()

	zipContent := []byte("mock-zip-bytes")
	sum := sha256.Sum256(zipContent)
	sumHex := hex.EncodeToString(sum[:])
	assetName := fmt.Sprintf("taskpod-1.2.0-%s.zip", runtime.GOARCH)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/lierth/taskpod/releases/latest":
			rel := githubRelease{
				TagName: "v1.2.0",
				Name:    "TaskPod v1.2.0",
				Body:    "Release notes",
				HTMLURL: "https://github.com/lierth/taskpod/releases/tag/v1.2.0",
				Assets: []githubAsset{
					{Name: assetName, Size: int64(len(zipContent)), BrowserDownloadURL: srv.URL + "/" + assetName},
					{Name: "SHA256SUMS.txt", BrowserDownloadURL: srv.URL + "/SHA256SUMS.txt"},
				},
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/SHA256SUMS.txt":
			_, _ = io.WriteString(w, fmt.Sprintf("%s  %s\n", sumHex, assetName))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := svc.GetSettings()
	cfg.ProxyMode = "off"
	_, _ = svc.UpdateSettings(cfg)
	svc.githubAPIBase = srv.URL
	svc.appVersion = "1.0.0"

	info, err := svc.CheckForUpdate()
	if err != nil {
		t.Fatalf("CheckForUpdate: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "1.2.0" || info.AssetName != assetName {
		t.Fatalf("unexpected update info: %+v", info)
	}
}

func TestFetchLatestReleaseFallsBackToWebWhenAPIRateLimited(t *testing.T) {
	assetName := fmt.Sprintf("taskpod-1.2.0-%s.zip", runtime.GOARCH)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/lierth/taskpod/releases/latest":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"message":"API rate limit exceeded"}`)
		case "/lierth/taskpod/releases/latest":
			http.Redirect(w, r, srv.URL+"/lierth/taskpod/releases/tag/v1.2.0", http.StatusFound)
		case "/lierth/taskpod/releases/tag/v1.2.0":
			_, _ = io.WriteString(w, "<html>release</html>")
		case "/lierth/taskpod/releases/expanded_assets/v1.2.0":
			_, _ = fmt.Fprintf(w,
				`<a href="/lierth/taskpod/releases/download/v1.2.0/%s">zip</a><a href="/lierth/taskpod/releases/download/v1.2.0/SHA256SUMS.txt">sums</a>`,
				assetName)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	rel, err := fetchLatestGitHubRelease(context.Background(), srv.Client(), srv.URL, srv.URL, "lierth/taskpod")
	if err != nil {
		t.Fatalf("fallback fetch: %v", err)
	}
	if rel.TagName != "v1.2.0" {
		t.Fatalf("unexpected tag: %+v", rel)
	}
	zipAsset, sumsAsset := selectMacOSZipAsset(rel.Assets, runtime.GOARCH)
	if zipAsset == nil || zipAsset.Name != assetName {
		t.Fatalf("expected %s, got %+v (assets=%+v)", assetName, zipAsset, rel.Assets)
	}
	if sumsAsset == nil || sumsAsset.BrowserDownloadURL != srv.URL+"/lierth/taskpod/releases/download/v1.2.0/SHA256SUMS.txt" {
		t.Fatalf("unexpected checksums asset: %+v", sumsAsset)
	}
}

func TestDownloadFileRetriesTruncatedResponse(t *testing.T) {
	content := bytes.Repeat([]byte("taskpod-update-"), 1024)
	sum := sha256.Sum256(content)
	wantSHA := hex.EncodeToString(sum[:])
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		if n == 1 {
			_, _ = w.Write(content[:len(content)/2])
			return
		}
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "update.zip")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gotSHA, err := downloadFileWithSHA256(ctx, srv.Client(), srv.URL+"/update.zip", dest, int64(len(content)), nil)
	if err != nil {
		t.Fatalf("download with retry: %v", err)
	}
	if gotSHA != wantSHA {
		t.Fatalf("sha mismatch: got %s want %s", gotSHA, wantSHA)
	}
	if atomic.LoadInt32(&attempts) < 2 {
		t.Fatalf("expected retry, attempts=%d", attempts)
	}
	data, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(data, content) {
		t.Fatalf("downloaded file mismatch: len=%d err=%v", len(data), err)
	}
}

func TestSendEmailAgainstMockSMTP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	var receivedData strings.Builder
	var rcpts []string
	doneCh := make(chan error, 1)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			doneCh <- err
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		writeLine := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
		writeLine("220 localhost mock SMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				doneCh <- err
				return
			}
			line = strings.TrimSpace(line)
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
				writeLine("250-localhost")
				writeLine("250 OK")
			case strings.HasPrefix(upper, "MAIL FROM:"):
				writeLine("250 OK")
			case strings.HasPrefix(upper, "RCPT TO:"):
				rcpts = append(rcpts, line)
				writeLine("250 OK")
			case upper == "DATA":
				writeLine("354 Start mail input")
				for {
					dataLine, err := r.ReadString('\n')
					if err != nil {
						doneCh <- err
						return
					}
					if strings.TrimRight(dataLine, "\r\n") == "." {
						break
					}
					receivedData.WriteString(dataLine)
				}
				writeLine("250 Queued")
			case upper == "QUIT":
				writeLine("221 Bye")
				doneCh <- nil
				return
			default:
				writeLine("250 OK")
			}
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	cfg := defaultAppSettings()
	cfg.EmailSMTPHost = "127.0.0.1"
	cfg.EmailSMTPPort = tcpAddr.Port
	cfg.EmailTLSMode = "none"
	cfg.EmailFrom = "bot@example.com"
	cfg.EmailTo = "alice@example.com, bob@example.com"

	payload := notificationPayload{
		Event:    NotifyEventFailure,
		TaskID:   "t1",
		TaskName: "每日备份",
		RunID:    "r1",
		Status:   "error",
		Summary:  "退出码 1: disk full",
		Error:    "退出码 1: disk full",
		ExitCode: 1,
		Time:     "2026-12-17 16:35:00",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sendEmail(ctx, cfg, payload); err != nil {
		t.Fatalf("sendEmail: %v", err)
	}
	if err := <-doneCh; err != nil {
		t.Fatalf("mock smtp error: %v", err)
	}
	if len(rcpts) != 2 {
		t.Fatalf("expected 2 recipients, got %v", rcpts)
	}
	body := receivedData.String()
	if !strings.Contains(body, "Subject: =?utf-8?b?") || !strings.Contains(body, "disk full") {
		t.Fatalf("unexpected email content: %q", body)
	}
	if chs := normalizeChannels([]string{"email", "webhook", "email"}); len(chs) != 2 || chs[0] != "email" {
		t.Fatalf("unexpected normalized channels: %v", chs)
	}
}

func TestParseScutilProxy(t *testing.T) {
	sample := `<dictionary> {
  HTTPEnable : 1
  HTTPPort : 7688
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7688
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 1
  SOCKSPort : 7688
  SOCKSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 1
  ProxyAutoConfigURLString : http://127.0.0.1:7688/proxy.pac
}`
	info := parseScutilProxy(sample)
	if info.HTTPProxy != "http://127.0.0.1:7688" {
		t.Fatalf("unexpected HTTPProxy: %q", info.HTTPProxy)
	}
	if info.HTTPSProxy != "http://127.0.0.1:7688" {
		t.Fatalf("unexpected HTTPSProxy: %q", info.HTTPSProxy)
	}
	if info.SOCKSProxy != "socks5://127.0.0.1:7688" {
		t.Fatalf("unexpected SOCKSProxy: %q", info.SOCKSProxy)
	}
	if info.PACURL != "http://127.0.0.1:7688/proxy.pac" {
		t.Fatalf("unexpected PACURL: %q", info.PACURL)
	}
}

func TestListTasksOrderIsDeterministicOnSameCreatedAt(t *testing.T) {
	dir := t.TempDir()
	svc, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("init service: %v", err)
	}
	defer svc.Shutdown()

	ts := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	svc.mu.Lock()
	for _, pair := range []struct{ id, name string }{
		{"c", "Task C"},
		{"a", "Task A"},
		{"b", "Task B"},
	} {
		svc.tasks[pair.id] = Task{ID: pair.id, Name: pair.name, CreatedAt: ts}
	}
	svc.mu.Unlock()

	first := svc.ListTasks()
	for i := 0; i < 20; i++ {
		got := svc.ListTasks()
		for idx := range first {
			if got[idx].ID != first[idx].ID {
				t.Fatalf("order changed on iteration %d: got %v want %v", i, got[idx].ID, first[idx].ID)
			}
		}
	}
	if first[0].Name != "Task A" || first[1].Name != "Task B" || first[2].Name != "Task C" {
		t.Fatalf("unexpected deterministic order: %s, %s, %s", first[0].Name, first[1].Name, first[2].Name)
	}
}

func TestRestartSkipsOverdueSchedulesInsteadOfCatchingUp(t *testing.T) {
	dir := t.TempDir()
	svc, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("init service: %v", err)
	}

	cronTask, err := svc.CreateTask(CreateTaskInput{
		Name:          "Nightly Backup",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho ran\n",
		ScheduleKind:  "cron",
		CronExpr:      "0 3 * * *",
	})
	if err != nil {
		t.Fatalf("create cron task: %v", err)
	}
	cronTask, err = svc.SetTaskActive(cronTask.ID, true)
	if err != nil {
		t.Fatalf("activate cron task: %v", err)
	}

	intervalTask, err := svc.CreateTask(CreateTaskInput{
		Name:          "Polling Check",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho ran\n",
		ScheduleKind:  "interval",
		EverySeconds:  300,
	})
	if err != nil {
		t.Fatalf("create interval task: %v", err)
	}
	intervalTask, err = svc.SetTaskActive(intervalTask.ID, true)
	if err != nil {
		t.Fatalf("activate interval task: %v", err)
	}

	oncePast := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	onceTask, err := svc.CreateTask(CreateTaskInput{
		Name:          "One-Shot Job",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho ran\n",
		ScheduleKind:  "once",
		StartAt:       oncePast.Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("create once task: %v", err)
	}
	onceTask, err = svc.SetTaskActive(onceTask.ID, true)
	if err != nil {
		t.Fatalf("activate once task: %v", err)
	}

	// Simulate overdue next_run_at values persisted before a reboot.
	ctx := context.Background()
	staleTime := time.Now().Add(-3 * time.Hour)
	cronTask.NextRunAt = staleTime
	intervalTask.NextRunAt = staleTime
	onceTask.NextRunAt = staleTime
	for _, tk := range []Task{cronTask, intervalTask, onceTask} {
		if err := svc.store.SaveTaskState(ctx, tk); err != nil {
			t.Fatalf("save stale state for %s: %v", tk.Name, err)
		}
	}
	svc.Shutdown()

	// Reopen as if the Mac rebooted and TaskPod relaunched.
	svc2, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("reopen service: %v", err)
	}
	defer svc2.Shutdown()

	now := time.Now()
	svc2.tickTasks(now)

	gotCron, _ := svc2.GetTask(cronTask.ID)
	if gotCron.Status != StatusActive || !gotCron.NextRunAt.After(now) || gotCron.IsRunning || gotCron.RunCount != 0 {
		t.Fatalf("cron task should fast-forward without running on restart: %+v", gotCron)
	}

	gotInterval, _ := svc2.GetTask(intervalTask.ID)
	if gotInterval.Status != StatusActive || !gotInterval.NextRunAt.After(now) || gotInterval.IsRunning || gotInterval.RunCount != 0 {
		t.Fatalf("interval task should fast-forward without running on restart: %+v", gotInterval)
	}

	gotOnce, _ := svc2.GetTask(onceTask.ID)
	if gotOnce.Status != StatusPaused || !gotOnce.NextRunAt.IsZero() || gotOnce.IsRunning || gotOnce.RunCount != 0 {
		t.Fatalf("overdue once task should pause without running on restart: %+v", gotOnce)
	}
}

func TestTickTasksSkipsSleepWakeMisfireButRunsWithinGraceWindow(t *testing.T) {
	dir := t.TempDir()
	svc, err := newTaskServiceWithDir(dir)
	if err != nil {
		t.Fatalf("init service: %v", err)
	}
	defer svc.Shutdown()

	// 1. Overdue beyond grace window (e.g. Mac slept across 03:00 and woke hours later) -> skip.
	sleptTask, err := svc.CreateTask(CreateTaskInput{
		Name:          "Slept Cron",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho slept\n",
		ScheduleKind:  "cron",
		CronExpr:      "0 3 * * *",
	})
	if err != nil {
		t.Fatalf("create slept task: %v", err)
	}
	sleptTask, err = svc.SetTaskActive(sleptTask.ID, true)
	if err != nil {
		t.Fatalf("activate slept task: %v", err)
	}

	now := time.Now()
	svc.mu.Lock()
	st := svc.tasks[sleptTask.ID]
	st.NextRunAt = now.Add(-(misfireGraceWindow + 30*time.Second))
	svc.tasks[sleptTask.ID] = st
	svc.mu.Unlock()

	svc.tickTasks(now)

	gotSlept, _ := svc.GetTask(sleptTask.ID)
	if gotSlept.IsRunning || gotSlept.RunCount != 0 || !gotSlept.NextRunAt.After(now) {
		t.Fatalf("misfired task past grace window should skip and advance: %+v", gotSlept)
	}

	// 2. Due within grace window (e.g. 2 seconds jitter) -> execute normally.
	dueTask, err := svc.CreateTask(CreateTaskInput{
		Name:          "On-Time Task",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho ontime\n",
		ScheduleKind:  "interval",
		EverySeconds:  60,
	})
	if err != nil {
		t.Fatalf("create due task: %v", err)
	}
	dueTask, err = svc.SetTaskActive(dueTask.ID, true)
	if err != nil {
		t.Fatalf("activate due task: %v", err)
	}

	svc.mu.Lock()
	dt := svc.tasks[dueTask.ID]
	dt.NextRunAt = now.Add(-2 * time.Second)
	svc.tasks[dueTask.ID] = dt
	svc.mu.Unlock()

	svc.tickTasks(now)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := svc.GetTask(dueTask.ID)
		if cur.RunCount >= 1 && !cur.IsRunning {
			if cur.LastSummary != "ontime" {
				t.Fatalf("unexpected summary: %q", cur.LastSummary)
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("expected task within grace window to execute")
}

func TestCronBitmaskEdgeCases(t *testing.T) {
	cases := []struct {
		expr string
		from time.Time
		want time.Time
	}{
		{
			expr: "59 23 29 2 *",
			from: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
			want: time.Date(2028, 2, 29, 23, 59, 0, 0, time.UTC),
		},
		{
			expr: "0 0 1 1 *",
			from: time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC),
			want: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			// Both dom=15 and dow=Mon are restricted -> OR semantics (June 15 2026 is Mon, next is Mon June 22).
			expr: "0 9 15 * mon",
			from: time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC),
			want: time.Date(2026, 6, 22, 9, 0, 0, 0, time.UTC),
		},
		{
			// Both dom=15 and dow=Wed -> hits Wed June 17 before July 15.
			expr: "30 14 15 * wed",
			from: time.Date(2026, 6, 15, 15, 0, 0, 0, time.UTC),
			want: time.Date(2026, 6, 17, 14, 30, 0, 0, time.UTC),
		},
		{
			expr: "5,35 2,22 * * *",
			from: time.Date(2026, 6, 15, 22, 35, 0, 0, time.UTC),
			want: time.Date(2026, 6, 16, 2, 5, 0, 0, time.UTC),
		},
	}
	for _, tc := range cases {
		got, err := nextCronTime(tc.expr, tc.from)
		if err != nil {
			t.Fatalf("cron %q from %v: %v", tc.expr, tc.from, err)
		}
		if !got.Equal(tc.want) {
			t.Fatalf("cron %q from %v: got %v, want %v", tc.expr, tc.from, got, tc.want)
		}
	}

	// Impossible calendar date (Feb 31) must return error cleanly.
	if _, err := nextCronTime("0 0 31 2 *", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("expected error for impossible Feb 31 cron")
	}
}

func TestDashboardSnapshotAndStateChangeSubscription(t *testing.T) {
	svc, err := newTaskServiceWithDir(t.TempDir())
	if err != nil {
		t.Fatalf("init service: %v", err)
	}
	defer svc.Shutdown()

	ch, unsub := svc.subscribeStateChanges()
	defer unsub()

	initial := svc.GetDashboard()
	if initial.Revision == 0 || len(initial.Tasks) != 0 {
		t.Fatalf("unexpected initial dashboard: %+v", initial)
	}

	task, err := svc.CreateTask(CreateTaskInput{
		Name:          "Push Test",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho hi\n",
		ScheduleKind:  "manual",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	select {
	case rev := <-ch:
		if rev <= initial.Revision {
			t.Fatalf("expected revision > %d, got %d", initial.Revision, rev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for state change push")
	}

	after := svc.GetDashboard()
	if len(after.Tasks) != 1 || after.Tasks[0].ID != task.ID || after.Summary.TotalCount != 1 {
		t.Fatalf("unexpected dashboard after create: %+v", after)
	}
}
