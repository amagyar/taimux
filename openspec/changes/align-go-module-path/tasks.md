# Tasks

## 1. Go Module & Import Path Alignment

- [ ] 1.1 Update `go.mod` module directive from `github.com/adev/taimux` to `github.com/amagyar/taimux` and run `go mod tidy` to verify `go.mod` and `go.sum` remain clean
- [ ] 1.2 Rewrite internal Go import paths across all `.go` files in `cmd/` and `internal/` from `github.com/adev/taimux/...` to `github.com/amagyar/taimux/...` and verify `go build ./...` compiles cleanly

## 2. Release Config & Guardrail Test

- [ ] 2.1 Update `.goreleaser.yaml` `-ldflags` targets (`Version`, `Commit`, `Date`) from `github.com/adev/taimux/internal/version.*` to `github.com/amagyar/taimux/internal/version.*` and verify `go build -ldflags "-X github.com/amagyar/taimux/internal/version.Version=0.0.0-test"` injects the version into `taimux version --format json`
- [ ] 2.2 Strengthen the `.goreleaser.yaml` test in `cmd/taimux/npm_test.go` to read the `module` directive from `go.mod` and assert `.goreleaser.yaml` targets `-X <module>/internal/version.{Version,Commit,Date}`, then verify `go test ./cmd/taimux -run TestDistributionConfig` (or matching test name) passes

## 3. Verification

- [ ] 3.1 Run `git grep "github.com/adev/taimux" -- ':!openspec/'` and verify zero matches remain outside archived OpenSpec history
- [ ] 3.2 Run `go test ./...` and verify the full test suite passes cleanly
