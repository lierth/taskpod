# macOS Packaging & Release Guide

Use [scripts/package.sh](../scripts/package.sh) to run tests, build the frontend, compile the macOS `.app` bundle via MyGo, verify codesigning, and produce `.dmg`, `.zip`, and `SHA256SUMS.txt`.

## Common Commands

```bash
# Default build for Apple Silicon (darwin/arm64)
./scripts/package.sh

# Intel build (darwin/amd64)
./scripts/package.sh --platform darwin/amd64

# Universal binary build
./scripts/package.sh --platform darwin/universal

# Custom signing identity and version override
./scripts/package.sh --version 1.0.0 --sign "Developer ID Application: Example (TEAMID)"
```

## Output Artifacts

Under `build/` (configurable via `--out`):

- `darwin-<arch>/TaskPod.app`
- `taskpod-<version>-<arch>.dmg`
- `taskpod-<version>-<arch>.zip` (used by the built-in GitHub Release updater)
- `SHA256SUMS.txt`

## Release Workflow

Pushing a version tag `vX.Y.Z` triggers `.github/workflows/release.yml`, which builds `arm64` and `amd64` packages on `macos-15` and publishes a GitHub Release with `SHA256SUMS.txt`.

## Packaging Task Zip Bundles

Validate and bundle task directories into importable `.zip` archives:

```bash
./scripts/pack-task.sh --test examples/hello-shell --out build/tasks
./scripts/pack-task.sh --all
```
