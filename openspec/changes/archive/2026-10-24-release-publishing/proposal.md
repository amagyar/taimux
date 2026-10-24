# Proposal

## Why

To make `taimux` effortless to adopt for both human developers (`brew install`) and AI coding harnesses (`npx -y taimux mcp`), `taimux` needs an automated cross-platform build and publishing pipeline that avoids dangerous `postinstall` scripts on `npm`.

## What Changes

- **CLI Version & Build Metadata (`taimux --version` / `taimux version`)**: Add build-time `version`, `commit`, and `date` injection via `-ldflags` and expose `--version` and `taimux version` (text/JSON) in the CLI and MCP `serverInfo`.
- **Zero-Script `npm` Platform Sub-Packages**: Add the `npm/` package structure consisting of the main `taimux` launcher package (`bin/taimux.js`) and platform-specific `optionalDependencies` (`@taimux/cli-darwin-arm64`, `@taimux/cli-darwin-x64`, `@taimux/cli-linux-x64`, `@taimux/cli-linux-arm64`) constrained by `"os"` and `"cpu"` fields with zero `postinstall` lifecycle scripts, plus a staging script (`scripts/stage-npm.mjs`) that populates binaries and syncs versions from release artifacts.
- **GoReleaser & GitHub Actions Release Pipeline**: Add `.goreleaser.yaml` and `.github/workflows/release.yml` to cross-compile `darwin`/`linux` (`amd64`/`arm64`) binaries, publish GitHub Releases and Homebrew Tap formulas, and publish the `@taimux/cli-*` and `taimux` packages to `npmjs`.

## Capabilities

### New Capabilities
- `package-distribution`: CLI version reporting, GoReleaser cross-compilation and Homebrew formula generation, and zero-`postinstall` `npm` platform sub-package resolution (`@taimux/cli-*`).

### Modified Capabilities
<!-- None -->

## Impact

- **Codebase**: Adds version reporting in `cmd/taimux/main.go` and `internal/mcp/server.go`, `.goreleaser.yaml`, `.github/workflows/release.yml`, `npm/` package manifests + `bin/taimux.js` launcher, and `scripts/stage-npm.mjs` with tests.
- **External Dependencies**: None at runtime (Node.js is only used when invoking the `npx taimux` wrapper).
