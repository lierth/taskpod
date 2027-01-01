package main

import (
	"strings"
	"time"
)

// Task status constants.
const (
	StatusDraft          = "draft"
	StatusActive         = "active"
	StatusPaused         = "paused"
	StatusMatchedStopped = "matched_stopped"
	StatusCompleted      = "completed"
	StatusErrorPaused    = "error_paused"
	StatusArchived       = "archived"
)

// Supported task runtime identifiers.
const (
	RuntimeShell  = "shell"
	RuntimePython = "python"
	RuntimeBinary = "binary"
)

// Supported output parsing modes.
const (
	OutputModeAuto     = "auto"
	OutputModePlain    = "plain"
	OutputModeProtocol = "protocol"
)

// Supported notification trigger events.
const (
	NotifyEventFailure      = "failure"
	NotifyEventSuccess      = "success"
	NotifyEventMatched      = "matched"
	NotifyEventOutputChange = "output_change"
)

// Schedule defines when a task should execute.
type Schedule struct {
	Kind         string `json:"kind"`         // "interval" | "cron" | "once" | "manual"
	EverySeconds int64  `json:"everySeconds"` // interval period in seconds
	CronExpr     string `json:"cronExpr"`     // 5-field cron expression for "cron"
	StartAt      string `json:"startAt"`      // RFC3339 timestamp for "once"
}

// EnvVar defines one task-scoped environment variable.
type EnvVar struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// Task combines task metadata, runtime configuration, schedule, notifications, and live state.
type Task struct {
	ID                    string    `json:"id"`
	Name                  string    `json:"name"`
	Description           string    `json:"description"`
	Version               string    `json:"version"`
	FileName              string    `json:"fileName"`
	PackageDir            string    `json:"packageDir"`
	ScriptPath            string    `json:"scriptPath"`
	ExternalPath          bool      `json:"externalPath"`
	Runtime               string    `json:"runtime"`     // "shell" | "python" | "binary"
	Interpreter           string    `json:"interpreter"` // optional interpreter override (e.g. "/bin/bash", "uv run")
	Args                  []string  `json:"args"`
	Env                   []EnvVar  `json:"env"`
	WorkingDir            string    `json:"workingDir"`
	OutputMode            string    `json:"outputMode"` // "auto" | "plain" | "protocol"
	Status                string    `json:"status"`
	Schedule              Schedule  `json:"schedule"`
	OnMatch               string    `json:"onMatch"` // "stop" | "continue"
	OnError               string    `json:"onError"` // "retry" | "continue" | "pause"
	ErrorThreshold        int       `json:"errorThreshold"`
	TimeoutSecond         int64     `json:"timeoutSecond"`
	NotifyChannels        []string  `json:"notifyChannels"` // ["telegram", "bark", "webhook", "email"]
	NotifyEvents          []string  `json:"notifyEvents"`   // ["failure", "success", "matched", "output_change"]
	NotifyPolicy          string    `json:"notifyPolicy"`   // "first_match" | "on_change" | "every_match"
	NotifyCooldownSeconds int64     `json:"notifyCooldownSeconds"`
	ConfigJSON            string    `json:"configJson"`
	Readme                string    `json:"readme"`
	CreatedAt             time.Time `json:"createdAt"`
	ArchivedAt            time.Time `json:"archivedAt"`

	// Runtime state (persisted in task_state table).
	NextRunAt               time.Time `json:"nextRunAt"`
	LastRunAt               time.Time `json:"lastRunAt"`
	RunCount                int       `json:"runCount"`
	ConsecutiveErrors       int       `json:"consecutiveErrors"`
	LastStatus              string    `json:"lastStatus"` // "success" | "matched" | "not_matched" | "error"
	LastSummary             string    `json:"lastSummary"`
	LastFingerprint         string    `json:"lastFingerprint"`
	LastOutputHash          string    `json:"lastOutputHash"`
	LastNotifiedFingerprint string    `json:"lastNotifiedFingerprint"`
	LastNotifiedAt          time.Time `json:"lastNotifiedAt"`
	LastStateJSON           string    `json:"lastStateJson"`
	LastDataJSON            string    `json:"lastDataJson"`
	LastError               string    `json:"lastError"`
	IsRunning               bool      `json:"isRunning"`
}

// TaskSettings holds user-editable settings for an existing task.
type TaskSettings struct {
	Name                  string   `json:"name"`
	Description           string   `json:"description"`
	Runtime               string   `json:"runtime"`
	Interpreter           string   `json:"interpreter"`
	Args                  []string `json:"args"`
	Env                   []EnvVar `json:"env"`
	WorkingDir            string   `json:"workingDir"`
	OutputMode            string   `json:"outputMode"`
	Kind                  string   `json:"kind"`
	EverySeconds          int64    `json:"everySeconds"`
	CronExpr              string   `json:"cronExpr"`
	StartAt               string   `json:"startAt"`
	OnMatch               string   `json:"onMatch"`
	OnError               string   `json:"onError"`
	ErrorThreshold        int      `json:"errorThreshold"`
	TimeoutSecond         int64    `json:"timeoutSecond"`
	NotifyChannels        []string `json:"notifyChannels"`
	NotifyEvents          []string `json:"notifyEvents"`
	NotifyPolicy          string   `json:"notifyPolicy"`
	NotifyCooldownSeconds int64    `json:"notifyCooldownSeconds"`
	ConfigJSON            string   `json:"configJson"`
}

// CreateTaskInput holds parameters for creating an inline script or linking a local binary/script.
type CreateTaskInput struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Runtime       string   `json:"runtime"`       // "shell" | "python" | "binary"
	Interpreter   string   `json:"interpreter"`   // optional override
	ScriptContent string   `json:"scriptContent"` // for inline shell/python creation
	BinaryPath    string   `json:"binaryPath"`    // for linked local binary/script
	Args          []string `json:"args"`
	WorkingDir    string   `json:"workingDir"`
	OutputMode    string   `json:"outputMode"`   // "auto" | "plain" | "protocol"
	ScheduleKind  string   `json:"scheduleKind"` // "interval" | "cron" | "once" | "manual"
	EverySeconds  int64    `json:"everySeconds"`
	CronExpr      string   `json:"cronExpr"`
	StartAt       string   `json:"startAt"`
}

// RunRecord captures one execution of a task.
type RunRecord struct {
	ID            string    `json:"id"`
	TaskID        string    `json:"taskId"`
	StartedAt     time.Time `json:"startedAt"`
	FinishedAt    time.Time `json:"finishedAt"`
	Status        string    `json:"status"` // "success" | "matched" | "not_matched" | "error"
	ExitCode      int       `json:"exitCode"`
	Summary       string    `json:"summary"`
	Error         string    `json:"error"`
	StdoutExcerpt string    `json:"stdoutExcerpt"`
	StderrExcerpt string    `json:"stderrExcerpt"`
	LogPath       string    `json:"logPath"`
	DurationMs    int64     `json:"durationMs"`
}

// DeliveryRecord tracks one notification attempt for one channel.
type DeliveryRecord struct {
	ID            string    `json:"id"`
	RunID         string    `json:"runId"`
	TaskID        string    `json:"taskId"`
	Channel       string    `json:"channel"` // "telegram" | "bark" | "webhook" | "email"
	Status        string    `json:"status"`  // "pending" | "sent" | "failed"
	Attempts      int       `json:"attempts"`
	MaxAttempts   int       `json:"maxAttempts"`
	NextAttemptAt time.Time `json:"nextAttemptAt"`
	LastError     string    `json:"lastError"`
	PayloadJSON   string    `json:"payloadJson"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// AppSettings holds local application settings.
type AppSettings struct {
	Theme             string `json:"theme"`             // "system" | "light" | "dark"
	ProxyMode         string `json:"proxyMode"`         // "system" | "off" | "custom"
	ProxyURL          string `json:"proxyUrl"`          // e.g. http://127.0.0.1:7890 or socks5://127.0.0.1:1080
	ProxyUsername     string `json:"proxyUsername"`
	ProxyPassword     string `json:"proxyPassword"`
	LaunchAtLogin     bool   `json:"launchAtLogin"`
	ShowInMenuBar     bool   `json:"showInMenuBar"`
	DefaultShell      string `json:"defaultShell"`      // e.g. /bin/zsh
	DefaultPython     string `json:"defaultPython"`     // optional override; auto-detected when empty
	ExtraPath         string `json:"extraPath"`         // colon-separated extra PATH entries
	DefaultTimeoutSec int64  `json:"defaultTimeoutSec"`
	DefaultMaxRetries int    `json:"defaultMaxRetries"`
	MaxConcurrency    int    `json:"maxConcurrency"`
	TelegramBotToken  string `json:"telegramBotToken"`
	TelegramChatID    string `json:"telegramChatId"`
	TelegramTemplate  string `json:"telegramTemplate"`
	BarkServerURL     string `json:"barkServerUrl"`
	BarkKey           string `json:"barkKey"`
	BarkLevel         string `json:"barkLevel"` // "active" | "timeSensitive" | "passive"
	BarkGroup         string `json:"barkGroup"`
	WebhookURL        string `json:"webhookUrl"`
	WebhookSecret     string `json:"webhookSecret"`
	WebhookHeaders    string `json:"webhookHeaders"` // optional "Header: Value" lines or JSON object
	EmailSMTPHost     string `json:"emailSmtpHost"`
	EmailSMTPPort     int    `json:"emailSmtpPort"`
	EmailUsername     string `json:"emailUsername"`
	EmailPassword     string `json:"emailPassword"`
	EmailFrom         string `json:"emailFrom"`
	EmailTo           string `json:"emailTo"`      // comma-separated recipient emails
	EmailTLSMode      string `json:"emailTlsMode"` // "tls" | "starttls" | "none"
	SystemNotify      bool   `json:"systemNotify"`
	AutoCheckUpdates  bool   `json:"autoCheckUpdates"`
}

// RuntimeInfo reports detected local runtime executables for UI hints.
type RuntimeInfo struct {
	Shell  string `json:"shell"`
	Python string `json:"python"`
	UV     string `json:"uv"`
}

// SystemProxyInfo reports the currently effective system or environment proxy.
type SystemProxyInfo struct {
	Enabled    bool   `json:"enabled"`
	Source     string `json:"source"` // "system" | "env" | "direct"
	HTTPProxy  string `json:"httpProxy"`
	HTTPSProxy string `json:"httpsProxy"`
	SOCKSProxy string `json:"socksProxy"`
	PACURL     string `json:"pacUrl"`
}

func defaultAppSettings() AppSettings {
	return AppSettings{
		Theme:             "system",
		ProxyMode:         "system",
		ProxyURL:          "",
		LaunchAtLogin:     false,
		ShowInMenuBar:     true,
		DefaultShell:      "/bin/zsh",
		DefaultPython:     "",
		ExtraPath:         "/opt/homebrew/bin:/usr/local/bin",
		DefaultTimeoutSec: 60,
		DefaultMaxRetries: 3,
		MaxConcurrency:    4,
		TelegramTemplate:  "[{{trigger}}] {{task}}\n{{summary}}\n时间: {{time}}{{urlLine}}",
		BarkServerURL:     "https://api.day.app",
		BarkLevel:         "timeSensitive",
		BarkGroup:         "TaskPod",
		WebhookURL:        "",
		WebhookSecret:     "",
		WebhookHeaders:    "",
		EmailSMTPHost:     "",
		EmailSMTPPort:     465,
		EmailUsername:     "",
		EmailPassword:     "",
		EmailFrom:         "",
		EmailTo:           "",
		EmailTLSMode:      "tls",
		SystemNotify:      true,
		AutoCheckUpdates:  true,
	}
}

// TraySummary summarizes task states for the menu bar and dashboard.
type TraySummary struct {
	ActiveCount  int `json:"activeCount"`
	RunningCount int `json:"runningCount"`
	MatchedCount int `json:"matchedCount"`
	ErrorCount   int `json:"errorCount"`
	PausedCount  int `json:"pausedCount"`
	ManualCount  int `json:"manualCount"`
	TotalCount   int `json:"totalCount"`
}

// DashboardSnapshot bundles tasks, summary, and monotonic state revision for single-roundtrip UI sync.
type DashboardSnapshot struct {
	Tasks    []Task      `json:"tasks"`
	Summary  TraySummary `json:"summary"`
	Revision uint64      `json:"revision"`
}

// TestTaskResult holds the output of a dry-run test execution.
type TestTaskResult struct {
	Status        string `json:"status"`
	ExitCode      int    `json:"exitCode"`
	Summary       string `json:"summary"`
	Error         string `json:"error"`
	Fingerprint   string `json:"fingerprint"`
	StdoutExcerpt string `json:"stdoutExcerpt"`
	StderrExcerpt string `json:"stderrExcerpt"`
	DurationMs    int64  `json:"durationMs"`
}

// ExportResult holds a zipped task package encoded as base64 for browser download.
type ExportResult struct {
	FileName      string `json:"fileName"`
	ContentBase64 string `json:"contentBase64"`
}

// UpdateInfo describes the latest GitHub Release compared to the running version.
type UpdateInfo struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	CanSelfUpdate  bool   `json:"canSelfUpdate"`
	ReleaseName    string `json:"releaseName"`
	ReleaseNotes   string `json:"releaseNotes"`
	ReleaseURL     string `json:"releaseUrl"`
	PublishedAt    string `json:"publishedAt"`
	AssetName      string `json:"assetName"`
	AssetSize      int64  `json:"assetSize"`
	DownloadURL    string `json:"downloadUrl"`
	ChecksumsURL   string `json:"checksumsUrl"`
}

// UpdateProgress reports download and installation progress for the UI.
type UpdateProgress struct {
	Stage           string `json:"stage"` // "idle" | "downloading" | "verifying" | "extracting" | "installing" | "relaunching" | "error"
	Percent         int    `json:"percent"`
	DownloadedBytes int64  `json:"downloadedBytes"`
	TotalBytes      int64  `json:"totalBytes"`
	Message         string `json:"message"`
	Error           string `json:"error"`
}

func normalizeRuntime(rt string) string {
	switch strings.ToLower(strings.TrimSpace(rt)) {
	case RuntimePython, "py":
		return RuntimePython
	case RuntimeBinary, "executable", "bin":
		return RuntimeBinary
	default:
		return RuntimeShell
	}
}

func normalizeOutputMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case OutputModePlain:
		return OutputModePlain
	case OutputModeProtocol:
		return OutputModeProtocol
	default:
		return OutputModeAuto
	}
}

func normalizeNotifyEvents(events []string, fallback []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(events))
	for _, ev := range events {
		ev = strings.ToLower(strings.TrimSpace(ev))
		switch ev {
		case NotifyEventFailure, NotifyEventSuccess, NotifyEventMatched, NotifyEventOutputChange:
			if !seen[ev] {
				seen[ev] = true
				out = append(out, ev)
			}
		}
	}
	if len(out) == 0 && len(fallback) > 0 {
		return append([]string(nil), fallback...)
	}
	return out
}

func cleanEnvVars(vars []EnvVar) []EnvVar {
	out := make([]EnvVar, 0, len(vars))
	seen := make(map[string]int)
	for _, v := range vars {
		k := strings.TrimSpace(v.Key)
		if k == "" {
			continue
		}
		clean := EnvVar{Key: k, Value: v.Value, Secret: v.Secret}
		if idx, ok := seen[k]; ok {
			out[idx] = clean
		} else {
			seen[k] = len(out)
			out = append(out, clean)
		}
	}
	return out
}

func cleanArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}
