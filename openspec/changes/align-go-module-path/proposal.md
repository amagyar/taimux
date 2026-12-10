# Proposal

## Why

`go.mod` and `.goreleaser.yaml` currently declare the Go module path as `github.com/adev/taimux`, while the public GitHub repository, Homebrew formula, npm manifests, `SECURITY.md`, and release signing metadata all point to `github.com/amagyar/taimux`. Aligning the Go module path before `v1.0` enables `go install github.com/amagyar/taimux/cmd/taimux@latest` and keeps build metadata, imports, and public repository URLs consistent in an isolated, reviewable diff.

## What Changes

- **BREAKING** (Go import path): Update the module path in `go.mod` from `github.com/adev/taimux` to `github.com/amagyar/taimux`.
- Rewrite internal Go import paths across all source and test files (`cmd/`, `internal/`) from `github.com/adev/taimux/...` to `github.com/amagyar/taimux/...`.
- Update `.goreleaser.yaml` `-ldflags` targets (`github.com/amagyar/taimux/internal/version.{Version,Commit,Date}`).
- Add a guardrail assertion in `cmd/taimux/npm_test.go` verifying `.goreleaser.yaml` `-ldflags` target the exact module path declared in `go.mod`.
- Out of scope (deferred): `debug.ReadBuildInfo()` fallback in `internal/version/version.go` and documenting `go install github.com/amagyar/taimux/cmd/taimux@latest` in `README.md` (to be added once a release tag is cut with the aligned module path).

## Capabilities

### New Capabilities

### Modified Capabilities
<!-- No runtime behavior changes; this is a mechanical module-path refactor (`skip_specs: true` in `.openspec.yaml`). -->

## Impact

- Module manifest: `go.mod`
- Go source and tests: 66 `.go` files across `cmd/taimux` and `internal/*`
- Release build configuration and guardrail test: `.goreleaser.yaml` (`ldflags`), `cmd/taimux/npm_test.go`
- Downstream Go importers (if any pre-`1.0` consumers import `github.com/adev/taimux`)
