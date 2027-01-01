package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

const settingsKeyApp = "app_settings"

// Store wraps MyGo's SQLite database for tasks, state, runs, deliveries, and settings.
type Store struct {
	db *sqlite.DB
}

func openStore(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, err
	}
	ctx := context.Background()
	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{BusyTimeout: 5 * time.Second})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	pragmas := []string{
		`PRAGMA journal_mode = WAL`,
		`PRAGMA synchronous = NORMAL`,
		`PRAGMA temp_store = MEMORY`,
		`PRAGMA cache_size = -16000`,
		`PRAGMA foreign_keys = ON`,
	}
	for _, stmt := range pragmas {
		if _, err := s.db.Execute(ctx, stmt); err != nil {
			return fmt.Errorf("migrate %q: %w", stmt[:minInt(len(stmt), 40)], err)
		}
	}
	ddl := []sqlite.Statement{
		{SQL: `CREATE TABLE IF NOT EXISTS tasks (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			version TEXT NOT NULL DEFAULT '',
			file_name TEXT NOT NULL,
			package_dir TEXT NOT NULL,
			script_path TEXT NOT NULL,
			external_path INTEGER NOT NULL DEFAULT 0,
			runtime TEXT NOT NULL,
			interpreter TEXT NOT NULL DEFAULT '',
			args_json TEXT NOT NULL DEFAULT '[]',
			env_json TEXT NOT NULL DEFAULT '[]',
			working_dir TEXT NOT NULL DEFAULT '',
			output_mode TEXT NOT NULL DEFAULT 'auto',
			status TEXT NOT NULL,
			schedule_kind TEXT NOT NULL,
			every_seconds INTEGER NOT NULL DEFAULT 300,
			cron_expr TEXT NOT NULL DEFAULT '',
			start_at TEXT NOT NULL DEFAULT '',
			on_match TEXT NOT NULL DEFAULT 'stop',
			on_error TEXT NOT NULL DEFAULT 'continue',
			error_threshold INTEGER NOT NULL DEFAULT 3,
			timeout_seconds INTEGER NOT NULL DEFAULT 60,
			notify_channels TEXT NOT NULL DEFAULT '[]',
			notify_events TEXT NOT NULL DEFAULT '["failure"]',
			notify_policy TEXT NOT NULL DEFAULT 'first_match',
			notify_cooldown_seconds INTEGER NOT NULL DEFAULT 0,
			config_json TEXT NOT NULL DEFAULT '{}',
			readme TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			archived_at TEXT NOT NULL DEFAULT ''
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS task_state (
			task_id TEXT PRIMARY KEY,
			next_run_at TEXT NOT NULL DEFAULT '',
			last_run_at TEXT NOT NULL DEFAULT '',
			run_count INTEGER NOT NULL DEFAULT 0,
			consecutive_errors INTEGER NOT NULL DEFAULT 0,
			last_status TEXT NOT NULL DEFAULT '',
			last_summary TEXT NOT NULL DEFAULT '',
			last_fingerprint TEXT NOT NULL DEFAULT '',
			last_output_hash TEXT NOT NULL DEFAULT '',
			last_notified_fingerprint TEXT NOT NULL DEFAULT '',
			last_notified_at TEXT NOT NULL DEFAULT '',
			last_state_json TEXT NOT NULL DEFAULT '{}',
			last_data_json TEXT NOT NULL DEFAULT '{}',
			last_error TEXT NOT NULL DEFAULT '',
			FOREIGN KEY(task_id) REFERENCES tasks(id) ON DELETE CASCADE
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS runs (
			id TEXT PRIMARY KEY,
			task_id TEXT NOT NULL,
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL,
			status TEXT NOT NULL,
			exit_code INTEGER NOT NULL DEFAULT 0,
			summary TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			stdout_excerpt TEXT NOT NULL DEFAULT '',
			stderr_excerpt TEXT NOT NULL DEFAULT '',
			log_path TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			FOREIGN KEY(task_id) REFERENCES tasks(id) ON DELETE CASCADE
		)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_runs_task_started ON runs(task_id, started_at DESC)`},
		{SQL: `CREATE TABLE IF NOT EXISTS deliveries (
			id TEXT PRIMARY KEY,
			run_id TEXT NOT NULL,
			task_id TEXT NOT NULL,
			channel TEXT NOT NULL,
			status TEXT NOT NULL,
			attempts INTEGER NOT NULL DEFAULT 0,
			max_attempts INTEGER NOT NULL DEFAULT 3,
			next_attempt_at TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			payload_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			FOREIGN KEY(task_id) REFERENCES tasks(id) ON DELETE CASCADE
		)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_deliveries_status_next ON deliveries(status, next_attempt_at)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_deliveries_task_created ON deliveries(task_id, created_at DESC)`},
		{SQL: `CREATE TABLE IF NOT EXISTS app_settings (
			key TEXT PRIMARY KEY,
			value_json TEXT NOT NULL
		)`},
	}
	if _, err := s.db.Transaction(ctx, ddl); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	return nil
}

func (s *Store) LoadSettings(ctx context.Context) (AppSettings, error) {
	cfg := defaultAppSettings()
	rows, err := s.db.Query(ctx, `SELECT value_json FROM app_settings WHERE key = ?`, settingsKeyApp)
	if err != nil {
		return cfg, err
	}
	if len(rows.Values) == 0 {
		return cfg, nil
	}
	raw := asString(rows.Values[0][0])
	if raw == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return defaultAppSettings(), nil
	}
	defaults := defaultAppSettings()
	if cfg.Theme == "" {
		cfg.Theme = defaults.Theme
	}
	if cfg.ProxyMode == "" {
		cfg.ProxyMode = defaults.ProxyMode
	}
	if cfg.DefaultShell == "" {
		cfg.DefaultShell = defaults.DefaultShell
	}
	if cfg.DefaultTimeoutSec <= 0 {
		cfg.DefaultTimeoutSec = defaults.DefaultTimeoutSec
	}
	if cfg.DefaultMaxRetries <= 0 {
		cfg.DefaultMaxRetries = defaults.DefaultMaxRetries
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = defaults.MaxConcurrency
	}
	if cfg.TelegramTemplate == "" {
		cfg.TelegramTemplate = defaults.TelegramTemplate
	}
	if cfg.BarkServerURL == "" {
		cfg.BarkServerURL = defaults.BarkServerURL
	}
	if cfg.BarkLevel == "" {
		cfg.BarkLevel = defaults.BarkLevel
	}
	if cfg.BarkGroup == "" {
		cfg.BarkGroup = defaults.BarkGroup
	}
	if cfg.EmailSMTPPort <= 0 {
		cfg.EmailSMTPPort = defaults.EmailSMTPPort
	}
	if cfg.EmailTLSMode == "" {
		cfg.EmailTLSMode = defaults.EmailTLSMode
	}
	return cfg, nil
}

func (s *Store) SaveSettings(ctx context.Context, cfg AppSettings) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.db.Execute(ctx, `
		INSERT INTO app_settings (key, value_json) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json
	`, settingsKeyApp, string(raw))
	return err
}

const (
	upsertTaskSQL = `
		INSERT INTO tasks (
			id, name, description, version, file_name, package_dir, script_path, external_path,
			runtime, interpreter, args_json, env_json, working_dir, output_mode, status,
			schedule_kind, every_seconds, cron_expr, start_at, on_match, on_error, error_threshold,
			timeout_seconds, notify_channels, notify_events, notify_policy, notify_cooldown_seconds,
			config_json, readme, created_at, archived_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			description = excluded.description,
			version = excluded.version,
			file_name = excluded.file_name,
			package_dir = excluded.package_dir,
			script_path = excluded.script_path,
			external_path = excluded.external_path,
			runtime = excluded.runtime,
			interpreter = excluded.interpreter,
			args_json = excluded.args_json,
			env_json = excluded.env_json,
			working_dir = excluded.working_dir,
			output_mode = excluded.output_mode,
			status = excluded.status,
			schedule_kind = excluded.schedule_kind,
			every_seconds = excluded.every_seconds,
			cron_expr = excluded.cron_expr,
			start_at = excluded.start_at,
			on_match = excluded.on_match,
			on_error = excluded.on_error,
			error_threshold = excluded.error_threshold,
			timeout_seconds = excluded.timeout_seconds,
			notify_channels = excluded.notify_channels,
			notify_events = excluded.notify_events,
			notify_policy = excluded.notify_policy,
			notify_cooldown_seconds = excluded.notify_cooldown_seconds,
			config_json = excluded.config_json,
			readme = excluded.readme,
			archived_at = excluded.archived_at
	`
	upsertTaskStateSQL = `
		INSERT INTO task_state (
			task_id, next_run_at, last_run_at, run_count, consecutive_errors,
			last_status, last_summary, last_fingerprint, last_output_hash,
			last_notified_fingerprint, last_notified_at, last_state_json, last_data_json, last_error
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id) DO UPDATE SET
			next_run_at = excluded.next_run_at,
			last_run_at = excluded.last_run_at,
			run_count = excluded.run_count,
			consecutive_errors = excluded.consecutive_errors,
			last_status = excluded.last_status,
			last_summary = excluded.last_summary,
			last_fingerprint = excluded.last_fingerprint,
			last_output_hash = excluded.last_output_hash,
			last_notified_fingerprint = excluded.last_notified_fingerprint,
			last_notified_at = excluded.last_notified_at,
			last_state_json = excluded.last_state_json,
			last_data_json = excluded.last_data_json,
			last_error = excluded.last_error
	`
	updateTaskStatusSQL = `UPDATE tasks SET status = ?, archived_at = ? WHERE id = ?`
	insertRunSQL        = `
		INSERT INTO runs (
			id, task_id, started_at, finished_at, status, exit_code,
			summary, error, stdout_excerpt, stderr_excerpt, log_path, duration_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	pruneRunsSQL = `
		DELETE FROM runs WHERE task_id = ? AND id NOT IN (
			SELECT id FROM runs WHERE task_id = ? ORDER BY started_at DESC LIMIT 200
		)`
	upsertDeliverySQL = `
		INSERT INTO deliveries (
			id, run_id, task_id, channel, status, attempts, max_attempts,
			next_attempt_at, last_error, payload_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			attempts = excluded.attempts,
			max_attempts = excluded.max_attempts,
			next_attempt_at = excluded.next_attempt_at,
			last_error = excluded.last_error,
			updated_at = excluded.updated_at
	`
)

func saveTaskStmt(t Task) sqlite.Statement {
	argsJSON, _ := json.Marshal(cleanArgs(t.Args))
	envJSON, _ := json.Marshal(cleanEnvVars(t.Env))
	channelsJSON, _ := json.Marshal(t.NotifyChannels)
	eventsJSON, _ := json.Marshal(t.NotifyEvents)
	extFlag := int64(0)
	if t.ExternalPath {
		extFlag = 1
	}
	return sqlite.Statement{
		SQL: upsertTaskSQL,
		Args: []any{
			t.ID, t.Name, t.Description, t.Version, t.FileName, t.PackageDir, t.ScriptPath, extFlag,
			t.Runtime, t.Interpreter, string(argsJSON), string(envJSON), t.WorkingDir, t.OutputMode, t.Status,
			t.Schedule.Kind, t.Schedule.EverySeconds, t.Schedule.CronExpr, t.Schedule.StartAt, t.OnMatch, t.OnError, int64(t.ErrorThreshold),
			t.TimeoutSecond, string(channelsJSON), string(eventsJSON), t.NotifyPolicy, t.NotifyCooldownSeconds,
			t.ConfigJSON, t.Readme, formatTime(t.CreatedAt), formatTime(t.ArchivedAt),
		},
	}
}

func saveTaskStateStmt(t Task) sqlite.Statement {
	return sqlite.Statement{
		SQL: upsertTaskStateSQL,
		Args: []any{
			t.ID, formatTime(t.NextRunAt), formatTime(t.LastRunAt), int64(t.RunCount), int64(t.ConsecutiveErrors),
			t.LastStatus, t.LastSummary, t.LastFingerprint, t.LastOutputHash,
			t.LastNotifiedFingerprint, formatTime(t.LastNotifiedAt), t.LastStateJSON, t.LastDataJSON, t.LastError,
		},
	}
}

func updateTaskStatusStmt(t Task) sqlite.Statement {
	return sqlite.Statement{
		SQL:  updateTaskStatusSQL,
		Args: []any{t.Status, formatTime(t.ArchivedAt), t.ID},
	}
}

func insertRunStmt(run RunRecord) sqlite.Statement {
	return sqlite.Statement{
		SQL: insertRunSQL,
		Args: []any{
			run.ID, run.TaskID, formatTime(run.StartedAt), formatTime(run.FinishedAt),
			run.Status, int64(run.ExitCode), run.Summary, run.Error,
			run.StdoutExcerpt, run.StderrExcerpt, run.LogPath, run.DurationMs,
		},
	}
}

func pruneRunsStmt(taskID string) sqlite.Statement {
	return sqlite.Statement{
		SQL:  pruneRunsSQL,
		Args: []any{taskID, taskID},
	}
}

func saveDeliveryStmt(d DeliveryRecord) sqlite.Statement {
	return sqlite.Statement{
		SQL: upsertDeliverySQL,
		Args: []any{
			d.ID, d.RunID, d.TaskID, d.Channel, d.Status, int64(d.Attempts), int64(d.MaxAttempts),
			formatTime(d.NextAttemptAt), d.LastError, d.PayloadJSON, formatTime(d.CreatedAt), formatTime(d.UpdatedAt),
		},
	}
}

func (s *Store) SaveTask(ctx context.Context, t Task) error {
	_, err := s.db.Transaction(ctx, []sqlite.Statement{
		saveTaskStmt(t),
		saveTaskStateStmt(t),
	})
	return err
}

func (s *Store) SaveTaskState(ctx context.Context, t Task) error {
	stmt := saveTaskStateStmt(t)
	_, err := s.db.Execute(ctx, stmt.SQL, stmt.Args...)
	return err
}

func (s *Store) SaveTaskStatusAndState(ctx context.Context, t Task) error {
	_, err := s.db.Transaction(ctx, []sqlite.Statement{
		updateTaskStatusStmt(t),
		saveTaskStateStmt(t),
	})
	return err
}

// SaveTaskStateBatch persists multiple task state (and optional status) updates in one transaction.
func (s *Store) SaveTaskStateBatch(ctx context.Context, tasks []Task, includeStatus []bool) error {
	if len(tasks) == 0 {
		return nil
	}
	stmts := make([]sqlite.Statement, 0, len(tasks)*2)
	for i, t := range tasks {
		if includeStatus != nil && i < len(includeStatus) && includeStatus[i] {
			stmts = append(stmts, updateTaskStatusStmt(t))
		}
		stmts = append(stmts, saveTaskStateStmt(t))
	}
	_, err := s.db.Transaction(ctx, stmts)
	return err
}

// RecordRunOutcome atomically persists a run record, updated task state, optional status change,
// optional run-history pruning, and any queued deliveries in a single SQLite transaction.
func (s *Store) RecordRunOutcome(
	ctx context.Context,
	run RunRecord,
	t Task,
	statusChanged bool,
	deliveries []DeliveryRecord,
	pruneRuns bool,
) error {
	stmts := make([]sqlite.Statement, 0, 3+len(deliveries))
	stmts = append(stmts, insertRunStmt(run))
	if pruneRuns {
		stmts = append(stmts, pruneRunsStmt(run.TaskID))
	}
	if statusChanged {
		stmts = append(stmts, updateTaskStatusStmt(t))
	}
	stmts = append(stmts, saveTaskStateStmt(t))
	for _, d := range deliveries {
		stmts = append(stmts, saveDeliveryStmt(d))
	}
	_, err := s.db.Transaction(ctx, stmts)
	return err
}

func (s *Store) ListTasks(ctx context.Context) ([]Task, error) {
	rows, err := s.db.Query(ctx, `
		SELECT
			t.id, t.name, t.description, t.version, t.file_name, t.package_dir, t.script_path, t.external_path,
			t.runtime, t.interpreter, t.args_json, t.env_json, t.working_dir, t.output_mode, t.status,
			t.schedule_kind, t.every_seconds, t.cron_expr, t.start_at, t.on_match, t.on_error, t.error_threshold,
			t.timeout_seconds, t.notify_channels, t.notify_events, t.notify_policy, t.notify_cooldown_seconds,
			t.config_json, t.readme, t.created_at, t.archived_at,
			COALESCE(st.next_run_at, ''), COALESCE(st.last_run_at, ''), COALESCE(st.run_count, 0),
			COALESCE(st.consecutive_errors, 0), COALESCE(st.last_status, ''), COALESCE(st.last_summary, ''),
			COALESCE(st.last_fingerprint, ''), COALESCE(st.last_output_hash, ''),
			COALESCE(st.last_notified_fingerprint, ''), COALESCE(st.last_notified_at, ''),
			COALESCE(st.last_state_json, '{}'), COALESCE(st.last_data_json, '{}'), COALESCE(st.last_error, '')
		FROM tasks t
		LEFT JOIN task_state st ON st.task_id = t.id
		ORDER BY t.created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	tasks := make([]Task, 0, len(rows.Values))
	for _, r := range rows.Values {
		var args []string
		_ = json.Unmarshal([]byte(asString(r[10])), &args)
		if args == nil {
			args = []string{}
		}
		var envVars []EnvVar
		_ = json.Unmarshal([]byte(asString(r[11])), &envVars)
		if envVars == nil {
			envVars = []EnvVar{}
		}
		var channels []string
		_ = json.Unmarshal([]byte(asString(r[23])), &channels)
		if channels == nil {
			channels = []string{}
		}
		var notifyEvents []string
		_ = json.Unmarshal([]byte(asString(r[24])), &notifyEvents)
		if notifyEvents == nil {
			notifyEvents = []string{}
		}
		tasks = append(tasks, Task{
			ID:           asString(r[0]),
			Name:         asString(r[1]),
			Description:  asString(r[2]),
			Version:      asString(r[3]),
			FileName:     asString(r[4]),
			PackageDir:   asString(r[5]),
			ScriptPath:   asString(r[6]),
			ExternalPath: asInt64(r[7]) != 0,
			Runtime:      normalizeRuntime(asString(r[8])),
			Interpreter:  asString(r[9]),
			Args:         args,
			Env:          envVars,
			WorkingDir:   asString(r[12]),
			OutputMode:   normalizeOutputMode(asString(r[13])),
			Status:       asString(r[14]),
			Schedule: Schedule{
				Kind:         asString(r[15]),
				EverySeconds: asInt64(r[16]),
				CronExpr:     asString(r[17]),
				StartAt:      asString(r[18]),
			},
			OnMatch:                 asString(r[19]),
			OnError:                 asString(r[20]),
			ErrorThreshold:          int(asInt64(r[21])),
			TimeoutSecond:           asInt64(r[22]),
			NotifyChannels:          channels,
			NotifyEvents:            notifyEvents,
			NotifyPolicy:            asString(r[25]),
			NotifyCooldownSeconds:   asInt64(r[26]),
			ConfigJSON:              asString(r[27]),
			Readme:                  asString(r[28]),
			CreatedAt:               parseTime(asString(r[29])),
			ArchivedAt:              parseTime(asString(r[30])),
			NextRunAt:               parseTime(asString(r[31])),
			LastRunAt:               parseTime(asString(r[32])),
			RunCount:                int(asInt64(r[33])),
			ConsecutiveErrors:       int(asInt64(r[34])),
			LastStatus:              asString(r[35]),
			LastSummary:             asString(r[36]),
			LastFingerprint:         asString(r[37]),
			LastOutputHash:          asString(r[38]),
			LastNotifiedFingerprint: asString(r[39]),
			LastNotifiedAt:          parseTime(asString(r[40])),
			LastStateJSON:           asString(r[41]),
			LastDataJSON:            asString(r[42]),
			LastError:               asString(r[43]),
		})
	}
	return tasks, nil
}

func (s *Store) DeleteTask(ctx context.Context, id string) error {
	_, err := s.db.Execute(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	return err
}

func (s *Store) InsertRun(ctx context.Context, run RunRecord) error {
	_, err := s.db.Transaction(ctx, []sqlite.Statement{
		insertRunStmt(run),
		pruneRunsStmt(run.TaskID),
	})
	return err
}

func (s *Store) ListRuns(ctx context.Context, taskID string, limit int) ([]RunRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	var (
		rows sqlite.Rows
		err  error
	)
	if taskID != "" {
		rows, err = s.db.Query(ctx, `
			SELECT id, task_id, started_at, finished_at, status, exit_code,
			       summary, error, stdout_excerpt, stderr_excerpt, log_path, duration_ms
			FROM runs WHERE task_id = ? ORDER BY started_at DESC LIMIT ?`, taskID, int64(limit))
	} else {
		rows, err = s.db.Query(ctx, `
			SELECT id, task_id, started_at, finished_at, status, exit_code,
			       summary, error, stdout_excerpt, stderr_excerpt, log_path, duration_ms
			FROM runs ORDER BY started_at DESC LIMIT ?`, int64(limit))
	}
	if err != nil {
		return nil, err
	}
	result := make([]RunRecord, 0, len(rows.Values))
	for _, r := range rows.Values {
		result = append(result, RunRecord{
			ID:            asString(r[0]),
			TaskID:        asString(r[1]),
			StartedAt:     parseTime(asString(r[2])),
			FinishedAt:    parseTime(asString(r[3])),
			Status:        asString(r[4]),
			ExitCode:      int(asInt64(r[5])),
			Summary:       asString(r[6]),
			Error:         asString(r[7]),
			StdoutExcerpt: asString(r[8]),
			StderrExcerpt: asString(r[9]),
			LogPath:       asString(r[10]),
			DurationMs:    asInt64(r[11]),
		})
	}
	return result, nil
}

func (s *Store) GetRun(ctx context.Context, runID string) (RunRecord, bool, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, task_id, started_at, finished_at, status, exit_code,
		       summary, error, stdout_excerpt, stderr_excerpt, log_path, duration_ms
		FROM runs WHERE id = ? LIMIT 1`, runID)
	if err != nil {
		return RunRecord{}, false, err
	}
	if len(rows.Values) == 0 {
		return RunRecord{}, false, nil
	}
	r := rows.Values[0]
	return RunRecord{
		ID:            asString(r[0]),
		TaskID:        asString(r[1]),
		StartedAt:     parseTime(asString(r[2])),
		FinishedAt:    parseTime(asString(r[3])),
		Status:        asString(r[4]),
		ExitCode:      int(asInt64(r[5])),
		Summary:       asString(r[6]),
		Error:         asString(r[7]),
		StdoutExcerpt: asString(r[8]),
		StderrExcerpt: asString(r[9]),
		LogPath:       asString(r[10]),
		DurationMs:    asInt64(r[11]),
	}, true, nil
}

func (s *Store) SaveDelivery(ctx context.Context, d DeliveryRecord) error {
	stmt := saveDeliveryStmt(d)
	_, err := s.db.Execute(ctx, stmt.SQL, stmt.Args...)
	return err
}

// NextPendingDelivery reports whether any delivery is pending and the earliest next_attempt_at.
func (s *Store) NextPendingDelivery(ctx context.Context) (bool, time.Time, error) {
	rows, err := s.db.Query(ctx, `
		SELECT next_attempt_at
		FROM deliveries
		WHERE status = 'pending'
		ORDER BY next_attempt_at ASC
		LIMIT 1`)
	if err != nil {
		return false, time.Time{}, err
	}
	if len(rows.Values) == 0 {
		return false, time.Time{}, nil
	}
	return true, parseTime(asString(rows.Values[0][0])), nil
}

func (s *Store) ListDeliveries(ctx context.Context, taskID string, limit int) ([]DeliveryRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	var (
		rows sqlite.Rows
		err  error
	)
	if taskID != "" {
		rows, err = s.db.Query(ctx, `
			SELECT id, run_id, task_id, channel, status, attempts, max_attempts,
			       next_attempt_at, last_error, payload_json, created_at, updated_at
			FROM deliveries WHERE task_id = ? ORDER BY created_at DESC LIMIT ?`, taskID, int64(limit))
	} else {
		rows, err = s.db.Query(ctx, `
			SELECT id, run_id, task_id, channel, status, attempts, max_attempts,
			       next_attempt_at, last_error, payload_json, created_at, updated_at
			FROM deliveries ORDER BY created_at DESC LIMIT ?`, int64(limit))
	}
	if err != nil {
		return nil, err
	}
	return scanDeliveries(rows), nil
}

func (s *Store) ListDueDeliveries(ctx context.Context, now time.Time) ([]DeliveryRecord, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, run_id, task_id, channel, status, attempts, max_attempts,
		       next_attempt_at, last_error, payload_json, created_at, updated_at
		FROM deliveries
		WHERE status = 'pending' AND (next_attempt_at = '' OR next_attempt_at <= ?)
		ORDER BY created_at ASC LIMIT 20`, formatTime(now))
	if err != nil {
		return nil, err
	}
	return scanDeliveries(rows), nil
}

func (s *Store) GetDelivery(ctx context.Context, id string) (DeliveryRecord, bool, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, run_id, task_id, channel, status, attempts, max_attempts,
		       next_attempt_at, last_error, payload_json, created_at, updated_at
		FROM deliveries WHERE id = ?`, id)
	if err != nil {
		return DeliveryRecord{}, false, err
	}
	list := scanDeliveries(rows)
	if len(list) == 0 {
		return DeliveryRecord{}, false, nil
	}
	return list[0], true, nil
}

func scanDeliveries(rows sqlite.Rows) []DeliveryRecord {
	out := make([]DeliveryRecord, 0, len(rows.Values))
	for _, r := range rows.Values {
		out = append(out, DeliveryRecord{
			ID:            asString(r[0]),
			RunID:         asString(r[1]),
			TaskID:        asString(r[2]),
			Channel:       asString(r[3]),
			Status:        asString(r[4]),
			Attempts:      int(asInt64(r[5])),
			MaxAttempts:   int(asInt64(r[6])),
			NextAttemptAt: parseTime(asString(r[7])),
			LastError:     asString(r[8]),
			PayloadJSON:   asString(r[9]),
			CreatedAt:     parseTime(asString(r[10])),
			UpdatedAt:     parseTime(asString(r[11])),
		})
	}
	return out
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

func asString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

func asInt64(v any) int64 {
	switch x := v.(type) {
	case nil:
		return 0
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	default:
		return 0
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
