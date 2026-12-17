# Task Format & Execution Protocol

TaskPod executes **Shell**, **Python**, and **Binary** tasks locally with isolated working directories, process-group timeout cleanup, secret redaction, and persistent SQLite logs.

## Package Layout

A task can be created inline, linked to a local executable path, imported from a single file, or imported as a directory / `.zip` package:

```text
my-task/
├── manifest.json   # Task metadata and defaults
├── run.sh          # Entry script or binary (run.py, tool, etc.)
├── README.md       # Optional documentation shown in the task drawer
└── .venv/          # Optional Python virtualenv (auto-detected, excluded from export)
```

### `manifest.json` (Schema v2)

```json
{
  "schema_version": 2,
  "name": "Daily Backup",
  "description": "Sync local notes to remote storage",
  "version": "1.0.0",
  "entry": "run.py",
  "runtime": "python",
  "interpreter": "",
  "args": ["--verbose"],
  "output_mode": "auto",
  "timeout_seconds": 60,
  "default_schedule": {
    "kind": "cron",
    "cron_expr": "0 9 * * *"
  },
  "default_notify_events": ["failure"]
}
```

- `runtime`: `shell` | `python` | `binary` (legacy `executable` from Event Monitor v1 packages is normalized to `binary`).
- `output_mode`:
  - `auto` (default): parses `stdout` as structured protocol JSON when valid; otherwise treats exit code `0` as `success`.
  - `plain`: pure exit-code mode (`0` = `success`, non-zero = `error`); the last non-empty line of `stdout` becomes the run summary.
  - `protocol`: strict JSON protocol mode (automatically used for legacy `schema_version: 1` packages).
- `default_schedule.kind`: `cron` (`cron_expr`), `interval` (`every_seconds`), `once` (`start_at` RFC3339), or `manual`.
- `default_notify_events`: any subset of `failure`, `success`, `matched`, `output_change`.

## Runtime Resolution

TaskPod augments `PATH` automatically for macOS GUI launches (`/opt/homebrew/bin`, `/usr/local/bin`, `~/.local/bin`, plus user-configured `extraPath`).

- **Shell (`shell`)**: uses custom `interpreter` -> script `#!` shebang -> global `defaultShell` (`/bin/zsh`) -> `/bin/sh`.
- **Python (`python`)**: uses custom `interpreter` (supports multi-word commands such as `uv run`) -> package `.venv/bin/python` -> global `defaultPython` -> `python3` in augmented `PATH`. Sets `PYTHONUNBUFFERED=1`.
- **Binary (`binary`)**: executes the entry file or linked path directly with configured `args`.

## Environment Variables

Every run receives:

- `TASKPOD_TASK_ID`, `TASKPOD_TASK_NAME`, `TASKPOD_RUN_ID`, `TASKPOD_TASK_DIR`
- `EVENT_MONITOR_EVENT_ID`, `EVENT_MONITOR_RUN_ID` (legacy compatibility aliases)
- Proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`) according to app proxy settings
- User-defined task environment variables (variables marked secret are redacted from logs and notifications)

## Structured JSON Protocol (Optional)

When `output_mode` is `auto` or `protocol`, TaskPod writes a JSON payload to `stdin`:

```json
{
  "task_id": "a1b2c3d4",
  "event_id": "a1b2c3d4",
  "run_id": "f9e8d7c6",
  "now": "2026-12-17T08:00:00Z",
  "previous_state": {},
  "config": {}
}
```

A protocol script prints a single JSON object to `stdout`:

```json
{
  "status": "matched",
  "summary": "Target condition reached",
  "state": { "cursor": 42 },
  "data": { "url": "https://example.com" },
  "fingerprint": "target-42"
}
```

## Scheduling

- **`cron`**: Standard 5-field expressions (`minute hour dom month dow`) supporting ranges, steps, lists, month/weekday names, and `@hourly` / `@daily` / `@weekly` / `@monthly` macros.
- **`interval`**: Fixed interval in seconds (`>= 1`).
- **`once`**: Single execution at an RFC3339 timestamp (or immediately when empty).
- **`manual`**: On-demand execution only (from the main window or menu bar).

## Notification Channels & Payloads

Each task can trigger notifications on any combination of `failure`, `success`, `matched`, and `output_change`, across **Telegram**, **Bark**, **Webhook**, and **Email (SMTP)** (plus macOS native notifications).

- **Telegram**: Supports customizable message templates with `{{task}}`, `{{trigger}}`, `{{status}}`, `{{summary}}`, `{{error}}`, `{{time}}`, `{{url}}`, and `{{urlLine}}`.
- **Bark**: Sends push notifications with configurable server URL, group, level (`active` / `timeSensitive` / `passive`), and click URL.
- **Email (SMTP)**: Supports **SSL/TLS (465)**, **STARTTLS (587)**, and **plain (25)** modes, multiple comma-separated recipients, UTF-8 headers/body, and automatic password redaction in logs.
- **Webhook**: Sends an HTTP `POST` (`Content-Type: application/json`, optional `X-TaskPod-Secret` header, and optional custom headers):

```json
{
  "event": "failure",
  "taskId": "a1b2c3d4",
  "taskName": "Daily Backup",
  "runId": "f9e8d7c6",
  "status": "error",
  "summary": "exit code 1: connection refused",
  "error": "exit code 1: connection refused",
  "exitCode": 1,
  "durationMs": 412,
  "fingerprint": "exit code 1: connection refused",
  "time": "2026-12-17 09:00:00",
  "url": ""
}
```

## Proxy Behavior

- **Follow System (`system`)**: Inspects the active macOS system proxy (`CFNetwork` / `scutil --proxy`) and environment variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`), displays active HTTP/HTTPS/SOCKS5/PAC proxies in Settings, and propagates them to child task processes.
- **Direct (`off`)**: Strips proxy environment variables and connects directly.
- **Custom (`custom`)**: Routes HTTP notifications, update checks, and child task proxy env vars through the configured HTTP/HTTPS/SOCKS5 proxy URL.
