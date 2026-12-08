# Tasks

## 1. Directory Trust Store and `taimux trust` CLI

- [x] 1.1 Implement `internal/config/trust.go` storing canonical trusted directories in `~/.config/taimux/trusted.json` (or `$XDG_CONFIG_HOME/taimux/trusted.json`) with atomic `0600` writes and symlink resolution; verify with unit tests in `internal/config/trust_test.go` covering add, check, revoke, list, and symlink canonicalization.
- [x] 1.2 Add `taimux trust [dir]` (plus `--revoke` and `--list`) subcommand in `cmd/taimux/main.go`; verify with CLI tests in `cmd/taimux/` that trusting and revoking directories updates the trust store and affects config loading.

## 2. Monotonic Project Config and Executable-Key Blocking

- [x] 2.1 Refactor `internal/config/config.go` to parse project `.taimux.yaml` into a separate presence-tracking struct, ignore untrusted project configs (recording provenance), reject `tmux.binary` and `sandbox.custom_command` from project configs, and enforce monotonic sandbox merging (`enabled`, `allow_network`, `containment`, and `writable_paths` subset check); verify with unit tests in `internal/config/config_test.go` covering every downgrade vector and trusted/untrusted cases.
- [x] 2.2 Add `MCPConfig` (`allow_image_override`, `allow_kill_all`, both defaulting to `false`) to `internal/config/config.go` (configurable only from global config, never weakened by project config) and emit the untrusted-config stderr notice in `cmd/taimux/main.go`; update existing CLI tests that create `.taimux.yaml` to trust their temp dirs and verify `go test ./internal/config/... ./cmd/taimux/...` passes.

## 3. MCP Policy Ceiling and Protection Reporting

- [x] 3.1 Enforce host policy ceiling in `internal/mcp/server.go` for `taimux_start` (reject `sandbox: false` when host enabled, reject `full -> native`, allow `native -> full`, gate `image` behind `mcp.allow_image_override`) and `taimux_kill` (gate `all: true` behind `mcp.allow_kill_all`) returning error code `policy_violation`; verify with security tests in `internal/mcp/security_test.go`.
- [x] 3.2 Include `protection` in `taimux_capture` structured responses (and confirm `taimux_list` includes `protection`); verify with unit/integration tests in `internal/mcp/`.

## 4. Watch HUD Badge, Effective-Policy Diagnostics, and Threat Model

- [x] 4.1 Deduplicate watch HUD formatting between `internal/tmux/watch.go` and `internal/tmux/contained_attach.go` and add the protection badge (`SANDBOXED` / `UNRESTRICTED` / `LEGACY`); verify with tests in `internal/tmux/watch_test.go` and `internal/tmux/contained_attach_test.go`.
- [x] 4.2 Surface loaded config paths, project trust status, and effective sandbox policy in `taimux doctor` (text and `--format json`) and `taimux start` output; verify with CLI tests in `cmd/taimux/`.
- [x] 4.3 Author `docs/THREAT_MODEL.md` documenting trusted vs. untrusted boundaries (human vs. agent and repository), policy ceiling guarantees, and explicit non-goals; verify links and accuracy against implemented behavior.
