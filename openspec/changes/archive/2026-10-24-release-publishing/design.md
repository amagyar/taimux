# Design

## Context

`taimux` is a pure-Go (`CGO_ENABLED=0`) single binary with zero C dependencies. Users install it either as a standalone CLI on macOS/Linux (via Homebrew or GitHub Releases) or via `npx -y taimux mcp` inside AI agent harnesses. See `proposal.md` for motivation and `specs/` for capability requirements.

## Goals / Non-Goals

**Goals:**
- Cross-compile reproducible static binaries for `darwin/arm64`, `darwin/amd64`, `linux/amd64`, and `linux/arm64` with embedded version metadata.
- Publish to `npmjs` using the `@taimux` scope (`@taimux/cli-darwin-arm64`, `@taimux/cli-darwin-x64`, `@taimux/cli-linux-x64`, `@taimux/cli-linux-arm64`) and the root `taimux` package with **zero `postinstall` scripts**.
- Automate GitHub Releases, Homebrew Tap formula updates, and `npm publish` via GitHub Actions on `v*` git tags.

**Non-Goals:**
- Supporting `postinstall` network downloaders (explicitly avoided for security and compatibility with `pnpm` v10+ / `--ignore-scripts`).
- Publishing native Windows `.exe` packages (since `taimux` targets macOS, Linux, and WSL2 `linux-x64`/`linux-arm64`).

## Decisions

### 1. Zero-Script `optionalDependencies` Architecture on `npm`
- **Decision**: Organize `npm/` into 5 packages:
  ```text
  npm/
    taimux/
      package.json          # name: "taimux", bin: { "taimux": "bin/taimux.js" }
      bin/taimux.js         # resolves @taimux/cli-${platform}-${arch}/bin/taimux
    cli-darwin-arm64/
      package.json          # name: "@taimux/cli-darwin-arm64", os: ["darwin"], cpu: ["arm64"]
    cli-darwin-x64/
      package.json          # name: "@taimux/cli-darwin-x64", os: ["darwin"], cpu: ["x64"]
    cli-linux-x64/
      package.json          # name: "@taimux/cli-linux-x64", os: ["linux"], cpu: ["x64"]
    cli-linux-arm64/
      package.json          # name: "@taimux/cli-linux-arm64", os: ["linux"], cpu: ["arm64"]
  ```
  When `npm`, `pnpm`, `yarn`, or `bun` installs `taimux`, the package manager automatically installs only the single `@taimux/cli-<os>-<cpu>` package matching the host platform and skips the other three.
- **Rationale**: Eliminates arbitrary code execution during `npm install` (`--ignore-scripts` works out of the box), leverages the npm registry CDN directly, and works seamlessly with `npx -y taimux mcp`.
- **Alternatives Considered**: `postinstall` script downloading from GitHub Releases (rejected: security risk and broken when lifecycle scripts are disabled).

### 2. Stdio-Transparent Node.js Launcher (`bin/taimux.js`)
- **Decision**: Use `child_process.spawnSync(binaryPath, process.argv.slice(2), { stdio: "inherit" })` in `npm/taimux/bin/taimux.js` (with fallback to `TAIMUX_BINARY_PATH` env var for local testing) and propagate exit codes or termination signals accurately.
- **Rationale**: `stdio: "inherit"` passes raw file descriptors (`0`, `1`, `2`) directly to the Go binary, which is required both for `taimux mcp` JSON-RPC over stdio and `taimux attach` interactive TTY attachment.

### 3. Build-Time Version Injection & Staging Script
- **Decision**: Define `Version = "dev"`, `Commit = "none"`, and `Date = "unknown"` in `internal/version/version.go` (injected via `-ldflags "-s -w -X github.com/adev/taimux/internal/version.Version={{.Version}} ..."` in `.goreleaser.yaml`) and provide `scripts/stage-npm.mjs` to synchronize versions across all 5 `package.json` files and copy compiled binaries into `npm/cli-*/bin/taimux` before `npm publish`.
- **Rationale**: Single source of truth for release versioning across Go binaries, Homebrew, MCP `serverInfo`, and npm packages.

## Risks / Trade-offs

- **[Risk] Publishing `taimux` before `@taimux/cli-*` packages causes missing dependency errors** → **Mitigation**: The release workflow and staging script publish the 4 `@taimux/cli-*` platform packages first and only publish the root `taimux` package after all platform packages succeed.
- **[Risk] Binary permissions lost during packaging** → **Mitigation**: `scripts/stage-npm.mjs` and `bin/taimux.js` ensure `0o755` executable permissions on the resolved binary before spawning.
