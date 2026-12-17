#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(CDPATH="" cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$ROOT_DIR"

# Avoid GOROOT / go binary version mismatch (e.g. Homebrew go + mise GOROOT).
unset GOROOT

PLATFORM="darwin/arm64"
VERSION=""
SIGN_IDENTITY="-"
OUT_DIR="build"
SKIP_TESTS=0
SKIP_DMG=0
SKIP_ZIP=0

usage() {
  cat <<'EOF'
Usage: ./scripts/package.sh [options]

Build and package TaskPod for macOS (.app, .dmg, .zip, SHA256SUMS.txt).

Options:
  --platform <target>   Target platform: darwin/arm64 (default), darwin/amd64, darwin/universal
  --version <version>   Override version from mygo.config.ts (e.g. 0.1.0)
  --sign <identity>     macOS signing identity (default: "-" ad-hoc signing)
  --out <dir>           Output directory relative to repo root or absolute (default: build)
  --skip-tests          Skip `go vet` and `go test -race`
  --skip-dmg            Do not create a .dmg disk image
  --skip-zip            Do not create a .zip archive
  -h, --help            Show this help message

Examples:
  ./scripts/package.sh
  ./scripts/package.sh --platform darwin/universal --version 0.2.0
  ./scripts/package.sh --sign "Developer ID Application: Example (TEAMID)"
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --platform)
      PLATFORM="${2:-}"
      shift 2
      ;;
    --version)
      VERSION="${2:-}"
      shift 2
      ;;
    --sign)
      SIGN_IDENTITY="${2:-}"
      shift 2
      ;;
    --out)
      OUT_DIR="${2:-}"
      shift 2
      ;;
    --skip-tests)
      SKIP_TESTS=1
      shift
      ;;
    --skip-dmg)
      SKIP_DMG=1
      shift
      ;;
    --skip-zip)
      SKIP_ZIP=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "error: unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

for cmd in go bun codesign ditto shasum; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "error: required tool '$cmd' not found in PATH" >&2
    exit 1
  fi
done

APP_NAME="$(sed -nE 's/^[[:space:]]*name:[[:space:]]*"([^"]+)".*/\1/p' mygo.config.ts | head -n 1)"
APP_NAME="${APP_NAME:-TaskPod}"

if [[ -z "$VERSION" ]]; then
  VERSION="$(sed -nE 's/^[[:space:]]*version:[[:space:]]*"([^"]+)".*/\1/p' mygo.config.ts | head -n 1)"
  VERSION="${VERSION:-1.0.1}"
fi

PLATFORM_DIR="${PLATFORM//\//-}"
ARCH_LABEL="${PLATFORM#darwin/}"
if [[ "$ARCH_LABEL" == "universal" ]]; then
  ARTIFACT_BASE="taskpod-${VERSION}-universal"
else
  ARTIFACT_BASE="taskpod-${VERSION}-${ARCH_LABEL}"
fi

echo "==> TaskPod packaging"
echo "    platform : ${PLATFORM}"
echo "    version  : ${VERSION}"
echo "    sign     : ${SIGN_IDENTITY}"
echo "    out      : ${OUT_DIR}"

if [[ "$SKIP_TESTS" -eq 0 ]]; then
  echo "==> Running go vet & race tests"
  go vet ./...
  go test -race ./...
fi

echo "==> Building signed .app bundle via mygo"
bunx mygo build \
  -skip-dmg \
  -platform "$PLATFORM" \
  -version "$VERSION" \
  -sign "$SIGN_IDENTITY" \
  -o "$OUT_DIR"

APP_PATH="${OUT_DIR}/${PLATFORM_DIR}/${APP_NAME}.app"
if [[ ! -d "$APP_PATH" ]]; then
  echo "error: expected app bundle not found at ${APP_PATH}" >&2
  exit 1
fi

echo "==> Verifying code signature"
codesign --verify --deep --strict "$APP_PATH"

ARTIFACTS=()

if [[ "$SKIP_ZIP" -eq 0 ]]; then
  ZIP_PATH="${OUT_DIR}/${ARTIFACT_BASE}.zip"
  echo "==> Creating ${ZIP_PATH}"
  rm -f "$ZIP_PATH"
  ditto -c -k --sequesterRsrc --keepParent "$APP_PATH" "$ZIP_PATH"
  ARTIFACTS+=("$ZIP_PATH")
fi

if [[ "$SKIP_DMG" -eq 0 ]]; then
  DMG_PATH="${OUT_DIR}/${ARTIFACT_BASE}.dmg"
  echo "==> Creating ${DMG_PATH}"
  rm -f "$DMG_PATH"

  STAGING_DIR="$(mktemp -d "${TMPDIR:-/tmp}/taskpod-dmg.XXXXXX")"
  cleanup() { rm -rf "$STAGING_DIR"; }
  trap cleanup EXIT

  DMG_SRC="${STAGING_DIR}/src"
  mkdir -p "$DMG_SRC"
  ditto "$APP_PATH" "${DMG_SRC}/${APP_NAME}.app"
  ln -s /Applications "${DMG_SRC}/Applications"

  TMP_DMG="${STAGING_DIR}/${ARTIFACT_BASE}.dmg"
  if diskutil image create from 2>&1 | grep -q "diskutil image create from"; then
    diskutil image create from \
      --format UDZO \
      --volumeName "$APP_NAME" \
      "$DMG_SRC" \
      "$TMP_DMG" >/dev/null
  else
    hdiutil create \
      -volname "$APP_NAME" \
      -srcfolder "$DMG_SRC" \
      -ov \
      -format UDZO \
      "$TMP_DMG" >/dev/null
  fi

  mv "$TMP_DMG" "$DMG_PATH"
  rm -rf "$STAGING_DIR"
  trap - EXIT
  ARTIFACTS+=("$DMG_PATH")
fi

if [[ "${#ARTIFACTS[@]}" -gt 0 ]]; then
  SUM_PATH="${OUT_DIR}/SHA256SUMS.txt"
  echo "==> Writing ${SUM_PATH}"
  (
    cd "$OUT_DIR"
    rm -f SHA256SUMS.txt
    shopt -s nullglob
    for file in "taskpod-${VERSION}-"*.zip "taskpod-${VERSION}-"*.dmg; do
      shasum -a 256 "$file" >> SHA256SUMS.txt
    done
  )
fi

echo ""
echo "==> Done! Build artifacts:"
du -sh "$APP_PATH"
if [[ "${#ARTIFACTS[@]}" -gt 0 ]]; then
  for file in "${ARTIFACTS[@]}"; do
    ls -lh "$file"
  done
fi
if [[ -f "${OUT_DIR}/SHA256SUMS.txt" ]]; then
  cat "${OUT_DIR}/SHA256SUMS.txt"
fi
