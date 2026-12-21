# Linux Web Server Deployment

TaskPod can run headless on Linux with the same task engine and Svelte frontend, managed through a browser with password authentication.

## Build

On macOS (cross-compile) or Linux:

```bash
chmod +x scripts/build-linux.sh
./scripts/build-linux.sh
# Optional:
GOARCH=arm64 OUT=build/taskpod-server-linux-arm64 ./scripts/build-linux.sh
```

This builds the frontend, compiles `go build -tags web`, and downloads the pinned `libSqlitecore.so` next to the binary. Deploy both `taskpod-server-linux-<arch>` and `libSqlitecore.so` in the same directory (or set `MYGO_NATIVE_SQLITECORE` to its path). Linux requires glibc 2.28 or newer (the SQLite native module requirement).

## Run

```bash
export TASKPOD_PASSWORD='change-this-password'
export TASKPOD_ADDR='127.0.0.1:8787'        # default; put HTTPS reverse proxy in front for remote access
export TASKPOD_DATA_DIR='/var/lib/taskpod'  # optional; defaults to ~/.config/TaskPod
./build/taskpod-server-linux-amd64
```

Open `http://127.0.0.1:8787` in a browser. The login page asks for `TASKPOD_PASSWORD`; a successful login sets an HttpOnly session cookie (valid for 7 days, cleared on server restart).

Environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `TASKPOD_PASSWORD` | required | Browser management password |
| `TASKPOD_ADDR` | `127.0.0.1:8787` | Listen address |
| `TASKPOD_DATA_DIR` | OS config dir / `TaskPod` | SQLite database, task files and logs |
| `TASKPOD_VERSION` | built-in fallback | Version shown by the update checker |
| `TASKPOD_GITHUB_TOKEN` / `GITHUB_TOKEN` / `GH_TOKEN` | unset | Optional token for GitHub API update checks |

## Docker Deployment

The root `Dockerfile` is a multi-stage build: frontend assets are built with Bun, the Go `-tags web` server is compiled, and the runtime is a non-root Debian slim image with `ca-certificates`, `tzdata`, and `python3`.

```bash
# Build the image locally
docker build -t taskpod:local .

# Run with a named data volume
docker run -d --name taskpod \
  -p 127.0.0.1:8787:8787 \
  -e TASKPOD_PASSWORD='change-this-password' \
  -e TZ=Asia/Shanghai \
  -v taskpod-data:/var/lib/taskpod \
  taskpod:local
```

Or with Docker Compose:

```bash
TASKPOD_PASSWORD='change-this-password' docker compose up -d --build
```

Compose runs the service on host port `${TASKPOD_PORT:-8787}`, stores data in the named volume `taskpod-data`, and defaults the container timezone to `Asia/Shanghai`. The container listens on `0.0.0.0:8787` internally; bind the host port to `127.0.0.1` or expose it behind an HTTPS reverse proxy. The image includes a healthcheck against `/api/session`.

The container runs as UID `10001` (`taskpod`). If you use a host bind mount instead of a named volume, make the directory writable by UID `10001`. Inside the container, task scripts see `/var/lib/taskpod` as the data directory; install any extra binaries or languages your tasks need with a derived image.

### Python environment and third-party packages

The image includes `python3`, `pip`, `venv`, `python3-dev`, and `build-essential`, so `py` tasks run with `python3` and packages with native extensions can be compiled during installation. Third-party packages are installed into the persistent data volume under `/var/lib/taskpod/python` (via `PYTHONUSERBASE`), so they survive container restarts:

```bash
# Install packages into the running container's persistent user site
docker exec taskpod python3 -m pip install --user requests

# Or from a requirements file
docker cp requirements.txt taskpod:/tmp/requirements.txt
docker exec taskpod python3 -m pip install --user -r /tmp/requirements.txt
```

Because `PIP_BREAK_SYSTEM_PACKAGES=1` and `PYTHONUSERBASE` are set in the image, `python3 -m pip install --user <package>` works without editing the system Python. A task-local `.venv` inside a task directory is also detected automatically by the Python runner. Both `bash` and `zsh` are installed, matching the desktop default shell.

## Security notes

- Bind `127.0.0.1` and expose it through an HTTPS reverse proxy (Caddy/Nginx). The session cookie is marked `Secure` when the request has TLS or `X-Forwarded-Proto: https`.
- API requests require the session cookie and `X-TaskPod-Request: 1`; login responses are delayed on wrong passwords.
- Passwords are compared in constant time and are read only from the environment, never stored in the database.
- Task scripts and binaries still run on the Linux host with the permissions of the server user; configure notifications/email/proxy in the web settings as on macOS.

Example systemd unit:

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

## Differences from the desktop app

- No tray icon or native window; browser tab is the management UI.
- Native file/folder pickers are hidden in web mode; import task packages/scripts with the file upload control and enter server paths directly for binary tasks.
- Self-replacing updates are macOS-desktop only; on Linux the update checker links to the GitHub Release page.
