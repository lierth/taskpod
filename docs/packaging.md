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

## Regenerating Bindings

Whenever exported Go methods or structs on `TaskService` change, regenerate `src/mygo.ts` before building:

```bash
bun run generate
```

## Local Release (Recommended)

Because GitHub Actions hosted macOS runners frequently queue, use [scripts/release.sh](../scripts/release.sh) to build both `arm64` and `amd64` packages locally in ~10 seconds and publish directly to GitHub Releases:

```bash
# One-time setup: store a Fine-Grained PAT (Contents: Read & Write on lierth/taskpod) in macOS Keychain
security add-generic-password -U -s taskpod-github-release -a lierth -w "<YOUR_PAT>"

# Build arm64 + amd64 (.dmg, .zip, SHA256SUMS.txt) and publish v1.0.0
./scripts/release.sh 1.0.0

# Build locally without uploading
./scripts/release.sh --build-only 1.0.0
```

## CI Fallback Workflow

`.github/workflows/release.yml` is kept as a manual `workflow_dispatch` fallback on `macos-latest` (20-minute timeout) and no longer triggers automatically on tag pushes.

## Packaging Task Zip Bundles

Validate and bundle task directories into importable `.zip` archives:

```bash
./scripts/pack-task.sh --test examples/hello-shell --out build/tasks
./scripts/pack-task.sh --all
```
