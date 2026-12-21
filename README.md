# TaskPod

TaskPod is a lightweight macOS menu-bar and desktop container for scheduling and running **Shell**, **Python**, and **Binary** tasks with configurable event-driven notifications.

## Features

- **Multi-Runtime Task Container**: Create Shell or Python scripts directly inside the app, import single files / directories / `.zip` task packages into isolated task directories, or link existing local binaries in place with custom arguments, working directories, and secret-masked environment variables.
- **Zero-Friction & Protocol Modes**: Run standard scripts by exit code (`0` = success, non-zero = error) out of the box, or use the structured JSON protocol (`matched` / `not_matched`, persistent `state`, `fingerprint`) for stateful monitoring.
- **Flexible Scheduling**: Supports 5-field **Cron** (with live next-run preview), fixed **Interval**, **Once**, and **Manual** tasks, with process-group timeout termination, overlap prevention, global concurrency limits, and failure retry/pause policies.
- **Event-Driven Notifications**: Trigger alerts on **Failure/Timeout**, **Success**, **Condition Matched**, or **Output Changed** via **Telegram**, **Bark**, **Generic Webhook (POST JSON)**, **Email (SMTP — TLS/STARTTLS/Plain)**, and macOS native notifications—with cooldowns, deduplication, and backoff retries.
- **macOS Native Experience**: Augmented `PATH` discovery for GUI launches (`/opt/homebrew/bin`, `/usr/local/bin`, `.venv`, custom `PATH`), live system proxy inspection (system / direct / custom HTTP & SOCKS5), SQLite persistence, full run logs, and GitHub Release auto-updates.

## Data Directory

All managed task containers, SQLite state (`taskpod.db`), and run logs are stored locally under `~/Library/Application Support/TaskPod`. Secrets (notification tokens, SMTP/proxy passwords, and secret task env vars) are automatically redacted from logs and error messages.

## Quick Start

```bash
# Install frontend dependencies
bun install

# Run in development mode
bun run dev

# Run Go vet and race tests
bun run test:go

# Typecheck and build frontend
bun run build:web

# Package a macOS .app / .dmg / .zip release
bun run package

# Build the headless Linux web server
./scripts/build-linux.sh

# Or build/run the Docker image
docker compose up -d --build   # requires TASKPOD_PASSWORD
```

## Documentation

- [Task Format & Protocol](docs/task-protocol.md)
- [macOS Packaging & Release Guide](docs/packaging.md)
- [Linux Web Server Deployment](docs/linux-server.md)

## Example Packages

Validate and pack the bundled examples with `scripts/pack-task.sh`:

```bash
./scripts/pack-task.sh --test examples/hello-shell --out build/examples
./scripts/pack-task.sh --test examples/hello-python --out build/examples
```
