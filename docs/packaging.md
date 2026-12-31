# macOS Packaging & Release Guide

[scripts/package.sh](../scripts/package.sh) runs Go vet/tests, builds the frontend, compiles and signs `TaskPod.app` via MyGo, and outputs `.dmg`, `.zip`, and `SHA256SUMS.txt` under `build/`.

## Build Packages

```bash
./scripts/package.sh                                  # Apple Silicon (darwin/arm64)
./scripts/package.sh --platform darwin/amd64          # Intel
./scripts/package.sh --platform darwin/universal      # Universal binary
./scripts/package.sh --version 1.2.0 --sign "Developer ID Application: ..."
```

Artifacts produced in `build/`:

- `darwin-<arch>/TaskPod.app`
- `taskpod-<version>-<arch>.dmg`
- `taskpod-<version>-<arch>.zip` (consumed by the in-app updater)
- `SHA256SUMS.txt`

When exported Go methods or structs on `TaskService` change, regenerate TypeScript bindings before building:

```bash
bun run generate
```

## Publish a Release

[scripts/release.sh](../scripts/release.sh) builds both `arm64` and `amd64` packages locally, pushes the current branch and tag, and creates the GitHub Release via the GitHub API. It requires a clean working tree on a local branch and a token with `Contents: Read and write` on `lierth/taskpod` (resolved from `GITHUB_TOKEN`/`GH_TOKEN`, macOS Keychain item `taskpod-github-release`, or `gh auth token`).

```bash
# One-time Keychain setup
security add-generic-password -U -s taskpod-github-release -a lierth -w "<YOUR_PAT>"

# Build + push branch/tag + publish GitHub Release
./scripts/release.sh <version>

# Build arm64 + amd64 locally without publishing
./scripts/release.sh --build-only <version>
```

## Pack Example Task Bundles

```bash
./scripts/pack-task.sh --test examples/hello-shell --out build/tasks
./scripts/pack-task.sh --all
```
