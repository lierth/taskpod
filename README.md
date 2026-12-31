<div align="center">

<img src="resources/icon.png" alt="TaskPod" width="72" />

<h1>TaskPod</h1>

<p><strong>Just write the script. Leave scheduling, logs, and alerts to TaskPod.</strong></p>

<p>A lightweight macOS menu-bar container and headless Linux/Docker web server for running <strong>Shell</strong>, <strong>Python</strong>, and <strong>Binary</strong> tasks — with zero-boilerplate scheduling, full run logs, and noise-free notifications.</p>

[![Latest Release](https://img.shields.io/github/v/release/lierth/taskpod?label=Release&style=for-the-badge&logo=github&logoColor=white&color=4F46E5)](https://github.com/lierth/taskpod/releases/latest)
[![macOS](https://img.shields.io/badge/macOS-Apple_Silicon_%26_Intel-1C1C21?style=for-the-badge&logo=apple&logoColor=white)](#macos-desktop--menu-bar-app)
[![Docker](https://img.shields.io/badge/Docker-Self--Hosted-0065E4?style=for-the-badge&logo=docker&logoColor=white)](#docker-compose-247-servers--nas)
[![Linux Web](https://img.shields.io/badge/Linux-Headless_Web-027968?style=for-the-badge&logo=linux&logoColor=white)](#headless-linux-binary)

[Why TaskPod?](#why-taskpod) · [Workflows](#common-workflows) · [Quick Start](#quick-start) · [Documentation](#documentation)

</div>

---

## Why TaskPod?

Small scripts quietly run half your daily infrastructure: nightly backups, restock or price checks, API monitors, and cleanup jobs.

Running them with raw `crontab` or `launchd` is fragile and invisible — GUI jobs lose your Homebrew/Python `PATH`, proxy env vars silently break requests, failures vanish into `/dev/null`, and every script ends up re-implementing Telegram/Email alerts and deduplication. Heavy orchestrators like Airflow or n8n are massive overkill for a Mac or single VPS.

**TaskPod sits in the sweet spot:**

- **One home for Shell, Python, and binaries** — Write scripts inline, drag in files/folders/`.zip` packages, or link an existing local executable in place.
- **Zero boilerplate, optional state** — Ordinary scripts work by exit code (`0` = success). Opt into a tiny stdin/stdout JSON protocol when you need persistent `state`, `fingerprint` deduplication, or auto-stop on match.
- **Reliable schedules** — 5-field Cron (with live next-run preview and `@daily`/`@hourly` macros), fixed intervals, one-shot timers, and manual runs — with overlap guards, process-group timeouts, concurrency limits, retries, and missed-run skipping on reboot/wake.
- **Noise-free notifications** — Alert on **failure**, **success**, **matched**, or **output change** via **Telegram**, **Bark**, **Email (SMTP)**, **Webhook**, and **macOS notifications**, with cooldowns, dedup policies, and backoff retries.
- **Works in real local environments** — Auto-resolves `/opt/homebrew/bin`, `.venv`, and `uv`, inspects and forwards your live macOS system proxy (HTTP/HTTPS/SOCKS5), and redacts secrets across logs and alerts.

| | `crontab` / `launchd` | **TaskPod** | Airflow / n8n |
| --- | --- | --- | --- |
| **Setup** | Manual plist / cron syntax | **Drop a script & toggle on** | Multi-container stack |
| **macOS `PATH` & Proxy** | Frequently breaks silently | **Auto-resolved & forwarded** | Manual per-workflow wiring |
| **Logs & History** | Redirect files yourself | **Built-in SQLite history & log viewer** | External DB & heavy UI |
| **Alerts & Dedup** | Re-implement per script | **5 channels + cooldowns + retries** | Plugin/node boilerplate |
| **Footprint** | Minimal, zero visibility | **Single Go binary + SQLite** | Hundreds of MBs–GBs RAM |

---

## Common Workflows

| Use Case | Runtime | Schedule | Mode | Alert Trigger |
| --- | --- | --- | --- | --- |
| **Nightly service & DB backups** | `Shell` / `Python` | `Cron` (`0 3 * * *`) | `Plain` | **Failure** → Telegram / Email |
| **Restock & price monitors** | `Python` | `Interval` (`5m`) | `Protocol` | **Matched** → Bark (`first_match` + stop) |
| **Website / API change watchers** | `Shell` / `Python` | `Interval` / `Cron` | `Plain` | **Output Changed** → Webhook / Telegram |
| **Local CLI & maintenance tools** | `Binary` / `Shell` | `Manual` / `Once` | `Plain` | One-click run with full log capture |

> Existing scripts need zero edits in **Auto / Plain** mode (exit code `0` = success, last stdout line = summary). For stateful checks, see [Task Format & Protocol](docs/task-protocol.md).

---

## Quick Start

### macOS Desktop & Menu-Bar App

1. Download the `.dmg` for **Apple Silicon (`arm64`)** or **Intel (`amd64`)** from [GitHub Releases](https://github.com/lierth/taskpod/releases/latest).
2. Drag **TaskPod.app** to `/Applications`, launch it, and drag in any `.sh`, `.py`, binary, folder, or `.zip`.
3. Check **Settings → Check for Updates** for one-click updates.

### Docker Compose (24/7 Servers & NAS)

Runs the same scheduler and password-protected web UI in a browser:

```bash
git clone https://github.com/lierth/taskpod.git
cd taskpod
TASKPOD_PASSWORD='change-this-password' docker compose up -d --build
```

Open `http://127.0.0.1:8787`. See [Linux Web Server & Docker](docs/linux-server.md) for `docker run`, persistent `pip` packages, and reverse-proxy HTTPS setup.

### Headless Linux Binary

```bash
./scripts/build-linux.sh
TASKPOD_PASSWORD='change-this-password' ./build/taskpod-server-linux-amd64
```

<details>
<summary><strong>Local Development & Packaging</strong></summary>

```bash
bun install            # Install frontend dependencies
bun run dev            # Run macOS desktop app in dev mode
bun run test:go        # Run Go race tests
bun run build:web      # Typecheck and build frontend
bun run package        # Build signed macOS .app / .dmg / .zip
```

</details>

---

## Storage & Security

- **Local-first data**: Tasks, SQLite state (`taskpod.db`), and full run logs live in `~/Library/Application Support/TaskPod` on macOS (or `TASKPOD_DATA_DIR` / `/var/lib/taskpod` on Linux & Docker).
- **Automatic secret redaction**: Bot tokens, Bark keys, SMTP/proxy passwords, webhook secrets, and secret task env vars are masked (`***`) in logs and error alerts.
- **Hardened web mode**: Reads `TASKPOD_PASSWORD` only from the environment, uses constant-time comparison with wrong-password delay, `HttpOnly`/`SameSite=Lax` cookies (`Secure` behind HTTPS), and `X-TaskPod-Request: 1` CSRF protection.

---

## Documentation

| Guide | Contents |
| --- | --- |
| [Task Format & Protocol](docs/task-protocol.md) | `manifest.json` schema, JSON protocol, runtime resolution, env vars, scheduling, webhooks, proxy |
| [Linux Web Server & Docker](docs/linux-server.md) | Docker Compose, persistent Python packages, Linux binary cross-compile, systemd unit, HTTPS |
| [macOS Packaging & Release](docs/packaging.md) | Building `arm64` / `amd64` / `universal` bundles, signing, bindings, local release script |
| [Examples](examples/) | Starter packages: [`hello-shell`](examples/hello-shell/) and [`hello-python`](examples/hello-python/) |
