# Proposal

## Why

Two trust-boundary gaps let advertised safety guarantees be bypassed silently (`REVIEW.md` findings `F1` and `F2`). First, a repo-local `.taimux.yaml` is merged after the user's global config without a trust gate, allowing an untrusted repository to execute an arbitrary binary via `tmux.binary` (even on `taimux ls`) or `sandbox.custom_command` and silently weaken a hardened global sandbox policy. Second, an AI agent connected via MCP can pass `sandbox: false` (or override `containment`, `engine`, `image`) to `taimux_start` or wipe all sessions with `taimux_kill {all: true}`, while the watch HUD and `doctor` output hide the effective protection level.

## What Changes

- **BREAKING**: Restrict project-level `.taimux.yaml` / `.taimux.yml` loading:
  - Never source `tmux.binary` or `sandbox.custom_command` from project-level config (CLI flags and global config only); reject or ignore them with an explicit error/warning.
  - Enforce monotonic (tighten-only) policy merging for project-level config: `sandbox.enabled` cannot change `true -> false`, `sandbox.allow_network` cannot change `false -> true`, `sandbox.containment` cannot downgrade `full -> native`, and `sandbox.writable_paths` must be a subset of the global writable paths when global sandboxing is enabled.
  - Add a per-directory trust gate (`taimux trust <dir>`, `taimux trust --revoke <dir>`, `taimux trust --list`) backed by `~/.config/taimux/trusted.json` (or `$XDG_CONFIG_HOME/taimux/trusted.json`); ignore `.taimux.yaml` in untrusted directories with a stderr notice.
- Enforce host configuration as a **policy ceiling** in MCP (`internal/mcp`):
  - Reject `taimux_start` calls that weaken host policy (e.g., `sandbox: false` when host `sandbox.enabled: true`, or `containment: "native"` when host `sandbox.containment: "full"`) with error code `policy_violation`.
  - Allow `containment` upgrades only in the tightening direction (`native -> full`).
  - Gate MCP `image` overrides behind `mcp.allow_image_override` (default `false`) and `taimux_kill {all: true}` behind `mcp.allow_kill_all` (default `false`).
- Surface effective policy and protection state:
  - Report loaded config paths, trust status, and effective sandbox policy in `taimux doctor` (text and JSON) and `taimux start`.
  - Show a protection badge (`SANDBOXED` / `UNRESTRICTED` / `LEGACY`) in the watch HUD (both native and contained paths) and include `protection` in `taimux_list` and `taimux_capture` responses.
- Add `docs/THREAT_MODEL.md` documenting trusted vs. untrusted parties (human vs. agent and repository) and policy-ceiling guarantees.

## Capabilities

### New Capabilities

### Modified Capabilities
- `sandbox-and-config`: Modify "Hierarchical configuration loading" (**BREAKING**) to require directory trust gating for project-level `.taimux.yaml`, forbid executable keys (`tmux.binary`, `sandbox.custom_command`) in project config, and enforce monotonic policy merging.
- `mcp-server`: Add policy-ceiling requirement preventing MCP tool arguments from weakening host sandbox/containment policy, gating `image` override and `taimux_kill {all: true}`, and exposing `protection` in `taimux_list` and `taimux_capture`.
- `session-management`: Modify "Human watch mode with emergency kill switch" and "Environment diagnostics command" so the watch HUD displays session protection level and `taimux doctor` reports loaded config provenance and effective sandbox policy.

## Impact

- `internal/config/`: Trust store (`trust.go`), monotonic project merge, executable-key stripping/rejection, `MCPConfig` (`allow_image_override`, `allow_kill_all`), config provenance metadata.
- `cmd/taimux/`: New `taimux trust` subcommand, effective-policy output in `doctor` and `start`, stderr notice when untrusted `.taimux.yaml` is ignored.
- `internal/mcp/`: Policy-ceiling enforcement in `server.go` / `jobs.go`, `policy_violation` error code, `protection` in `taimux_capture` output.
- `internal/tmux/`: Protection badge in watch HUD (`watch.go` and `contained_attach.go`, deduplicated).
- `docs/THREAT_MODEL.md`: Initial threat model documentation.
