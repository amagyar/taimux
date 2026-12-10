# Design

## Context

See `proposal.md` (Why) for motivation. The repository (`git` remote, Homebrew tap, `npm/*/package.json`, `README.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, and `cmd/taimux/release_integrity_test.go`) already uses `github.com/amagyar/taimux`. Only Go's module identity still references `github.com/adev/taimux`:

- `go.mod` (`module github.com/adev/taimux`)
- 66 `.go` source and test files under `cmd/` and `internal/`
- `.goreleaser.yaml` (`-X github.com/adev/taimux/internal/version.{Version,Commit,Date}`)

There are no public Go library packages outside `cmd/` and `internal/`, and the project is pre-`v1.0` (`v0.2.1`).

## Goals / Non-Goals

**Goals:**
- Align `go.mod`, all internal Go import paths, and `.goreleaser.yaml` `-ldflags` to `github.com/amagyar/taimux` with zero runtime behavior change.
- Prevent future drift between `go.mod` and `.goreleaser.yaml` via an automated test assertion.
- Verify the full test suite and `-ldflags` version injection after the rename.

**Non-Goals:**
- Changing `internal/version/version.go` runtime behavior (e.g., adding `runtime/debug.ReadBuildInfo()` fallback for `go install` builds).
- Modifying `openspec/specs/` capabilities (`skip_specs: true`).
- Adding `go install github.com/amagyar/taimux/cmd/taimux@latest` to `README.md` prior to cutting a release tag with the aligned module path.
- Modifying historical archived change docs under `openspec/changes/archive/`.

## Decisions

### 1. Keep the change strictly mechanical
- **Decision:** Perform only the module-path rename, import-path rewrite, `.goreleaser.yaml` ldflags update, and a guardrail test. Defer `debug.ReadBuildInfo()` fallback in `internal/version/version.go` to a separate change if desired.
- **Rationale:** Mixing runtime behavior changes into a 68-file mechanical diff complicates code review and `git bisect`.
- **Alternatives considered:** Adding `debug.ReadBuildInfo()` in the same PR so `go install` binaries automatically report version/commit metadata without `-ldflags`. Deferred to keep the diff pure.

### 2. Guardrail test in `cmd/taimux/npm_test.go`
- **Decision:** Strengthen the existing `.goreleaser.yaml` check in `cmd/taimux/npm_test.go` (which currently only checks substring `"internal/version.Version"`) to parse the `module` directive from `go.mod` and assert that `.goreleaser.yaml` contains `-X <module>/internal/version.Version=`, `-X <module>/internal/version.Commit=`, and `-X <module>/internal/version.Date=`.
- **Rationale:** A substring check silently passes even if `go.mod` and `.goreleaser.yaml` diverge, which would break version injection on release builds without failing `go test`.
- **Alternatives considered:** Hardcoding `"github.com/amagyar/taimux/internal/version.Version"` in the test. Reading `go.mod` directly ensures the two files stay coupled automatically.

### 3. Defer `README.md` `go install` documentation until the next tag
- **Decision:** Do not add `go install github.com/amagyar/taimux/cmd/taimux@latest` to `README.md` in this change.
- **Rationale:** Existing tags (`v0.1.0`..`v0.2.1`) still declare `module github.com/adev/taimux`, so `@latest` will fail module-path verification against the Go proxy until a new tag is published after this change merges.

## Risks / Trade-offs

- **Pre-`1.0` external `go install` / module consumers using `github.com/adev/taimux`** -> Expected pre-`1.0` breaking change; no public Go library packages exist outside `cmd/` and `internal/`.
- **Stray references left behind in non-Go files or build configs** -> Mitigated by running `git grep "github.com/adev/taimux" -- ':!openspec/'` and verifying zero matches, plus running `go test ./...` and a test build with `-ldflags` matching `.goreleaser.yaml`.
