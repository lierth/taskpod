# Linux Web Server & Docker Deployment

TaskPod runs headlessly on Linux with the same scheduler and Svelte UI, served over HTTP with password authentication.

## Docker Compose (Recommended)

```bash
TASKPOD_PASSWORD='change-this-password' docker compose up -d --build
```

Default port is `${TASKPOD_PORT:-8787}`, timezone defaults to `Asia/Shanghai`, and data persists in the `taskpod-data` volume (`/var/lib/taskpod`). Bind to `127.0.0.1` or place behind an HTTPS reverse proxy for remote access.

The container runs as non-root UID `10001` (`taskpod`) — if using a host bind mount, ensure UID `10001` can write to it.

### Persistent Python Packages

The image includes `python3`, `pip`, `venv`, `bash`, and `zsh`, with `PYTHONUSERBASE=/var/lib/taskpod/python` so user-installed packages survive container restarts:

```bash
docker exec taskpod python3 -m pip install --user requests
```

Task-local `.venv` directories inside a task folder are also detected automatically.

## Standalone Linux Binary

Requires glibc 2.28+ (native SQLite module requirement). Cross-compile from macOS or build on Linux:

```bash
./scripts/build-linux.sh
# ARM64:
GOARCH=arm64 OUT=build/taskpod-server-linux-arm64 ./scripts/build-linux.sh
```

Deploy `taskpod-server-linux-<arch>` alongside `libSqlitecore.so` (or point `MYGO_NATIVE_SQLITECORE` to its path):

```bash
export TASKPOD_PASSWORD='change-this-password'
export TASKPOD_ADDR='127.0.0.1:8787'
export TASKPOD_DATA_DIR='/var/lib/taskpod'
./build/taskpod-server-linux-amd64
```

### Example systemd Unit

```ini
[Unit]
Description=TaskPod web server
After=network.target

[Service]
User=taskpod
Environment=TASKPOD_PASSWORD=change-this-password
Environment=TASKPOD_ADDR=127.0.0.1:8787
Environment=TASKPOD_DATA_DIR=/var/lib/taskpod
ExecStart=/opt/taskpod/taskpod-server-linux-amd64
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

## Environment Variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `TASKPOD_PASSWORD` | required | Browser login password (never stored in SQLite) |
| `TASKPOD_ADDR` | `127.0.0.1:8787` | Listen address |
| `TASKPOD_DATA_DIR` | OS config dir / `TaskPod` | SQLite database, tasks, and logs |
| `TASKPOD_VERSION` | built-in fallback | Version reported by the update checker |
| `TASKPOD_GITHUB_TOKEN` / `GITHUB_TOKEN` / `GH_TOKEN` | unset | Optional token for GitHub API update checks |

## Security & Web-Mode Notes

- Expose behind an HTTPS reverse proxy (Caddy / Nginx). Session cookies last 7 days (cleared on restart), are `HttpOnly` + `SameSite=Lax`, and set `Secure` when TLS or `X-Forwarded-Proto: https` is present.
- Mutating API calls require the session cookie and `X-TaskPod-Request: 1`; wrong passwords are rate-delayed and compared in constant time.
- Native file/folder pickers and macOS self-updates are unavailable in web mode; import tasks via file upload, enter server paths directly for linked binaries, and download updates from GitHub Releases.
