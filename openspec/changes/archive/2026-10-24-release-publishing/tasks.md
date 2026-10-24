# Tasks

## 1. CLI & MCP Version Metadata (`package-distribution`)

- [x] 1.1 Create `internal/version/version.go` (`Version`, `Commit`, `Date`, `Info()`), wire `taimux --version` and `taimux version [--format json]` in `cmd/taimux/main.go`, update `internal/mcp/server.go` to use `version.Version` in `initialize`, and verify with unit tests in `cmd/taimux/main_test.go`.

## 2. Zero-Script `npm` Wrapper & `@taimux/cli-*` Platform Sub-Packages (`package-distribution`)

- [x] 2.1 Create the `npm/` package manifests (`npm/taimux/package.json` with `optionalDependencies` and `npm/cli-darwin-arm64`, `npm/cli-darwin-x64`, `npm/cli-linux-x64`, `npm/cli-linux-arm64` with `os`/`cpu` constraints and zero install scripts) and implement the stdio-transparent launcher `npm/taimux/bin/taimux.js`.
- [x] 2.2 Implement `scripts/stage-npm.mjs` to synchronize package versions and stage compiled platform binaries into `npm/cli-*/bin/taimux` with `0755` permissions, and verify with automated tests in `cmd/taimux/npm_test.go` that the manifests contain zero lifecycle scripts and `bin/taimux.js` executes the compiled `taimux` binary cleanly.

## 3. GoReleaser & GitHub Actions Release Pipeline (`package-distribution`)

- [x] 3.1 Create `.goreleaser.yaml` (building `CGO_ENABLED=0` binaries for `darwin`/`linux` on `amd64`/`arm64`, checksums, and Homebrew Tap formula) and `.github/workflows/release.yml` (running tests, GoReleaser, `scripts/stage-npm.mjs`, and publishing `@taimux/cli-*` followed by `taimux`), document installation (`npx taimux`, `npm i -g taimux`, `brew install`) in `README.md`, and verify `.goreleaser.yaml` structure in tests.
