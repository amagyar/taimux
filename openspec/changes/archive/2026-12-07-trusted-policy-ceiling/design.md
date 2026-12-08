# Design

## Context

See `proposal.md` for motivation (`REVIEW.md` findings `F1` and `F2`). Currently:
- `internal/config/config.go` (`LoadFromPaths`) unmarshals `.taimux.yaml` directly into the global `Config` struct, allowing any repo-local file to overwrite `tmux.binary`, `sandbox.custom_command`, `sandbox.enabled`, `sandbox.allow_network`, `sandbox.containment`, and `sandbox.writable_paths`.
- `internal/mcp/server.go` copies `args.Sandbox`, `args.Containment`, `args.Engine`, and `args.Image` directly onto `sbCfg` and allows `taimux_kill {all: true}` unconditionally.
- `internal/tmux/watch.go` and `internal/tmux/contained_attach.go` render separate HUD strings that omit session protection level.
- `cmd/taimux/main.go` (`doctor` and `start`) does not report which config files were loaded or the effective sandbox policy.

## Goals / Non-Goals

**Goals:**
- Prevent untrusted repositories from executing arbitrary binaries or weakening global sandbox policy.
- Prevent MCP clients/agents from weakening host-configured confinement or performing destructive namespace-wide kills unless explicitly opted in.
- Make effective policy and session protection visibly auditable in `doctor`, `start`, watch HUD, `taimux_list`, and `taimux_capture`.

**Non-Goals:**
- Changing the default value of `sandbox.enabled` or `sandbox.allow_network` (covered separately by `read-boundary`).
- Adding cryptographic signing of `.taimux.yaml` files.

## Decisions

1. **Per-directory trust store in user config (`internal/config/trust.go`)**
   - Store canonical (`filepath.EvalSymlinks` + `filepath.Clean`) trusted directory paths in `~/.config/taimux/trusted.json` (or `$XDG_CONFIG_HOME/taimux/trusted.json`), with `0600` permissions and atomic write-rename.
   - `taimux trust [dir]` adds a directory; `taimux trust --revoke [dir]` removes it; `taimux trust --list` prints trusted directories.
   - When `findProjectConfig(workDir)` finds `.taimux.yaml`, check whether its containing directory is trusted. If untrusted, skip merging it, record `ProjectConfigIgnored: true` in config provenance, and emit a single concise stderr notice (`taimux: ignoring untrusted project config <path>; run 'taimux trust <dir>' to allow`).
   - *Alternative considered:* Hashing `.taimux.yaml` content on trust. Deferred to keep UX simple; executable keys are already forbidden and policy overrides are strictly monotonic even in trusted dirs.

2. **Two-phase YAML unmarshal for project config (`internal/config/config.go`)**
   - Unmarshal project `.taimux.yaml` into a separate presence-tracking struct (`projectFileConfig` with pointer fields) rather than mutating the global `Config` directly.
   - Reject `tmux.binary` or `sandbox.custom_command` if present in a trusted project config with a clear `policy_violation` / config error (and never read them from untrusted configs).
   - Enforce monotonic merge against the global config:
     - `sandbox.enabled`: cannot transition `true -> false`.
     - `sandbox.allow_network`: cannot transition `false -> true`.
     - `sandbox.containment`: cannot transition `full -> native`.
     - `sandbox.writable_paths`: when global `sandbox.enabled == true`, every resolved project writable path must be equal to or inside one of the resolved global writable paths.
   - Return provenance metadata (`LoadResult` or `Config.Provenance` with `GlobalPath`, `ProjectPath`, `ProjectTrusted`, `ProjectIgnored`) so `doctor` and `start` can display it.

3. **MCP policy ceiling (`internal/config` + `internal/mcp`)**
   - Add `MCPConfig` to `config.Config`: `AllowImageOverride bool` (`allow_image_override`, default `false`) and `AllowKillAll bool` (`allow_kill_all`, default `false`).
   - In `internal/mcp/server.go`, validate `taimux_start` arguments against `s.Config.Sandbox`:
     - If `s.Config.Sandbox.Enabled && args.Sandbox != nil && !*args.Sandbox` → return `&app.Error{Code: "policy_violation", ...}`.
     - If `s.Config.Sandbox.Containment == "full" && args.Containment == "native"` → `policy_violation`.
     - If `args.Image != ""` and `!s.Config.MCP.AllowImageOverride` → `policy_violation`.
   - In `taimux_kill`, if `args.All && !s.Config.MCP.AllowKillAll` → `policy_violation`.
   - Include `protection` in `taimux_capture` structured JSON output (and verify `taimux_list` already includes `protection` from `SessionInfo`).

4. **Shared Watch HUD formatter (`internal/tmux/watch.go`, `internal/tmux/contained_attach.go`)**
   - Extract a shared helper `formatWatchHUD(name, protection string)` used by both native tmux watch mode and contained watch mode so the badge (`SANDBOXED` / `UNRESTRICTED` / `LEGACY`) is consistent and not duplicated.

## Risks / Trade-offs

- [Risk] Existing tests that write a temporary `.taimux.yaml` in `t.TempDir()` will fail once untrusted project configs are ignored → Mitigation: provide a test helper or `LoadFromPaths` option / `taimux trust` call in existing CLI/config tests, and explicitly test both trusted and untrusted paths.
- [Risk] Breaking change for users who relied on repo-local `.taimux.yaml` without trusting the directory → Mitigation: clear stderr notice with the exact `taimux trust <dir>` command, and `**BREAKING**` documented in proposal/changelog.
