# syntax=docker/dockerfile:1

FROM oven/bun:1 AS web
WORKDIR /src
COPY package.json bun.lock ./
RUN bun install --frozen-lockfile
COPY index.html vite.config.ts tsconfig.json ./
COPY src ./src
RUN bun run build:web

FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY --from=web /src/dist ./dist
RUN CGO_ENABLED=0 GOOS=linux go build -tags web -trimpath -ldflags="-s -w" -o /out/taskpod-server .

# The SQLite plugin loads a native Zig library; bundle it beside the binary
# for the target architecture (pinned to mygo v0.10.0's native-sqlitecore release).
RUN set -eux; \
    arch="$(go env GOARCH)"; \
    case "$arch" in \
      amd64) url="https://github.com/egoist/mygo/releases/download/native-sqlitecore/Sqlitecore-linux-amd64-81aad721b6fd.so"; sha="81aad721b6fd3673bca25436d9521b2896e4b01e75fa6d41af1b52cd1485fd33" ;; \
      arm64) url="https://github.com/egoist/mygo/releases/download/native-sqlitecore/Sqlitecore-linux-arm64-2a0725d65873.so"; sha="2a0725d6587388fefe3f04b28f9eafbd66b2f67aa6d413f89aee32238d1ff4ef" ;; \
      *) echo "unsupported architecture: $arch" >&2; exit 1 ;; \
    esac; \
    mkdir -p /out/native; \
    curl -fsSL "$url" -o /out/native/libSqlitecore.so; \
    echo "$sha  /out/native/libSqlitecore.so" | sha256sum -c -

FROM debian:bookworm-slim
RUN apt-get update \
  && apt-get install -y --no-install-recommends \
    ca-certificates tzdata bash zsh curl \
    python3 python3-pip python3-venv python3-dev build-essential \
  && rm -rf /var/lib/apt/lists/*
RUN useradd --system --uid 10001 --home-dir /var/lib/taskpod --create-home --shell /usr/sbin/nologin taskpod \
  && mkdir -p /var/lib/taskpod/python \
  && chown -R taskpod:taskpod /var/lib/taskpod
COPY --from=build /out/taskpod-server /usr/local/bin/taskpod-server
COPY --from=build /out/native/libSqlitecore.so /usr/local/bin/libSqlitecore.so

ENV TASKPOD_ADDR=0.0.0.0:8787 \
    TASKPOD_DATA_DIR=/var/lib/taskpod \
    MYGO_NATIVE_SQLITECORE=/usr/local/bin/libSqlitecore.so \
    PYTHONUSERBASE=/var/lib/taskpod/python \
    PIP_BREAK_SYSTEM_PACKAGES=1 \
    PATH=/var/lib/taskpod/python/bin:${PATH}

USER taskpod
WORKDIR /var/lib/taskpod
VOLUME ["/var/lib/taskpod"]
EXPOSE 8787

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD python3 -c "import os,urllib.request; p=os.environ.get('TASKPOD_ADDR','0.0.0.0:8787').rsplit(':',1)[-1]; urllib.request.urlopen('http://127.0.0.1:'+p+'/api/session', timeout=2)" || exit 1

ENTRYPOINT ["/usr/local/bin/taskpod-server"]
