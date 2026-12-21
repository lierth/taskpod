#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(CDPATH="" cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$ROOT_DIR"
unset GOROOT

TARGET_GOOS="${GOOS:-linux}"
TARGET_GOARCH="${GOARCH:-amd64}"
OUT="${OUT:-build/taskpod-server-${TARGET_GOOS}-${TARGET_GOARCH}}"

case "$TARGET_GOOS/$TARGET_GOARCH" in
  linux/amd64)
    NATIVE_URL="https://github.com/egoist/mygo/releases/download/native-sqlitecore/Sqlitecore-linux-amd64-81aad721b6fd.so"
    NATIVE_SHA="81aad721b6fd3673bca25436d9521b2896e4b01e75fa6d41af1b52cd1485fd33"
    ;;
  linux/arm64)
    NATIVE_URL="https://github.com/egoist/mygo/releases/download/native-sqlitecore/Sqlitecore-linux-arm64-2a0725d65873.so"
    NATIVE_SHA="2a0725d6587388fefe3f04b28f9eafbd66b2f67aa6d413f89aee32238d1ff4ef"
    ;;
  *)
    echo "error: unsupported target ${TARGET_GOOS}/${TARGET_GOARCH}" >&2
    exit 1
    ;;
esac

echo "==> Building web frontend"
bun run build:web

echo "==> Building TaskPod web server (${TARGET_GOOS}/${TARGET_GOARCH})"
CGO_ENABLED=0 GOOS="$TARGET_GOOS" GOARCH="$TARGET_GOARCH" \
  go build -tags web -trimpath -o "$OUT" .

OUT_DIR="$(dirname "$OUT")"
NATIVE_LIB="${OUT_DIR}/libSqlitecore.so"
echo "==> Downloading native SQLite library to ${NATIVE_LIB}"
curl -fsSL "$NATIVE_URL" -o "$NATIVE_LIB"
if command -v sha256sum >/dev/null 2>&1; then
  printf '%s  %s\n' "$NATIVE_SHA" "$NATIVE_LIB" | sha256sum -c -
else
  printf '%s  %s\n' "$NATIVE_SHA" "$NATIVE_LIB" | shasum -a 256 -c -
fi

ls -lh "$OUT" "$NATIVE_LIB"
