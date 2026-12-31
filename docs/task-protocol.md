# Task Format & Execution Protocol

TaskPod runs **Shell**, **Python**, and **Binary** tasks with isolated working directories, process-group timeout cleanup, secret redaction, and SQLite run history.

## Package Layout

Tasks can be created inline, linked to a local executable path, imported from a single file, or imported as a directory / `.zip` package:

```text
my-task/
├── manifest.json   # Metadata and default settings
├── run.sh          # Entry script or binary (run.py, tool, etc.)
├── README.md       # Optional notes shown in the task drawer
└── .venv/          # Optional Python virtualenv (auto-detected, excluded from export)
```

### `manifest.json`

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

- `runtime`: `shell` | `python` | `binary`
- `output_mode`:
  - `auto` (default): parses `stdout` as JSON protocol when valid; otherwise uses exit code `0` = `success`.
  - `plain`: exit-code mode (`0` = `success`, non-zero = `error`); the last non-empty `stdout` line becomes the summary.
  - `protocol`: strict JSON protocol mode.
- `default_schedule.kind`: `cron` (`cron_expr`), `interval` (`every_seconds`), `once` (`start_at` RFC3339), or `manual`.
- `default_notify_events`: any subset of `failure`, `success`, `matched`, `output_change`.

## Runtime Resolution

TaskPod augments `PATH` for macOS GUI launches (`/opt/homebrew/bin`, `/usr/local/bin`, `~/.local/bin`, `~/.cargo/bin`, plus `extraPath`).

| Runtime | Resolution Order |
| --- | --- |
| **Shell (`shell`)** | Custom `interpreter` → script `#!` shebang → global `defaultShell` (`/bin/zsh`) → `/bin/sh` |
| **Python (`python`)** | Custom `interpreter` (supports multi-word commands like `uv run`) → package `.venv/bin/python` → global `defaultPython` → `python3` in augmented `PATH` (`PYTHONUNBUFFERED=1`) |
| **Binary (`binary`)** | Executes the entry file or linked path directly with configured `args` |

## Environment Variables

Every run receives:

- `TASKPOD_TASK_ID`, `TASKPOD_TASK_NAME`, `TASKPOD_RUN_ID`, `TASKPOD_TASK_DIR`
- Proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`) according to app proxy settings
- User-defined task environment variables (secret variables are masked as `***` in logs and alerts)

## Structured JSON Protocol (Optional)

In `auto` or `protocol` mode, TaskPod writes JSON to `stdin`:

```json
{
  "task_id": "a1b2c3d4",
  "run_id": "f9e8d7c6",
  "now": "2026-12-17T08:00:00Z",
  "previous_state": {},
  "config": {}
}
```

Print a single JSON object to `stdout` (`status` must be `matched` or `not_matched`):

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

- **`cron`**: Standard 5-field expressions (`minute hour dom month dow`) supporting ranges, steps, lists, month/weekday names, and `@hourly` / `@daily` / `@weekly` / `@monthly` / `@yearly`.
- **`interval`**: Fixed interval in seconds (`>= 1`).
- **`once`**: Single execution at an RFC3339 timestamp (or immediately when empty).
- **`manual`**: On-demand execution only.
- **Misfire handling**: Overdue schedules missed while TaskPod was stopped (e.g. reboot) or asleep beyond a 60-second grace window are skipped rather than caught up immediately — `cron` and `interval` tasks advance to their next future slot, and overdue `once` tasks pause.

## Notifications

Trigger any combination of `failure`, `success`, `matched`, and `output_change` across:

- **Telegram**: Custom templates using `{{task}}`, `{{trigger}}`, `{{status}}`, `{{summary}}`, `{{error}}`, `{{time}}`, `{{url}}`, `{{urlLine}}`.
- **Bark**: Configurable server URL, group, level (`active` / `timeSensitive` / `passive`), and click URL.
- **Email (SMTP)**: SSL/TLS (`465`), STARTTLS (`587`), or plain (`25`), comma-separated recipients, UTF-8 headers/body.
- **Webhook**: HTTP `POST` (`Content-Type: application/json`, optional `X-TaskPod-Secret` and custom headers):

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

## Proxy Modes

- **`system`**: Detects active macOS system proxy (`scutil --proxy`) and proxy env vars, propagating them to notifications and child tasks.
- **`off`**: Strips proxy env vars and connects directly.
- **`custom`**: Routes notifications, update checks, and child tasks through the configured HTTP/HTTPS/SOCKS5 proxy URL.
