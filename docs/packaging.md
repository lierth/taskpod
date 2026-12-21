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

## Local Release

The GitHub Actions release workflow has been removed. [scripts/release.sh](../scripts/release.sh) builds both `arm64` and `amd64` packages locally, pushes the current branch and tag to `origin`, and publishes the GitHub Release directly with the GitHub API.

```bash
# One-time setup: store a Fine-Grained PAT (Contents: Read & Write on lierth/taskpod) in macOS Keychain
security add-generic-password -U -s taskpod-github-release -a lierth -w "<YOUR_PAT>"

# Build arm64 + amd64 (.dmg, .zip, SHA256SUMS.txt), push branch + tag, and publish v1.0.0
./scripts/release.sh 1.0.0

# Build locally without uploading
./scripts/release.sh --build-only 1.0.0
```

The script validates the token belongs to an account with write access to `lierth/taskpod` before building, and refuses to release from a dirty working tree or detached HEAD. Tokens are resolved from `GITHUB_TOKEN`/`GH_TOKEN`, the `taskpod-github-release` Keychain item, or `gh auth token` (preferring the `lierth` account).

## Packaging Task Zip Bundles

Validate and bundle task directories into importable `.zip` archives:

```bash
./scripts/pack-task.sh --test examples/hello-shell --out build/tasks
./scripts/pack-task.sh --all
```
