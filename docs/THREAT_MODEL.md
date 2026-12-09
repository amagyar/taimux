# Threat Model

This document describes the trust boundaries, security guarantees, and explicit non-goals of `taimux`.

## Actors and Trust Levels

| Actor / Input | Trust Level | Notes |
| :--- | :--- | :--- |
| **Human operator** | Trusted | Owns the host user account, global config (`$XDG_CONFIG_HOME/taimux/config.yaml` / `~/.config/taimux/config.yaml`), CLI flags, and the directory trust store (`$XDG_CONFIG_HOME/taimux/trusted.json` / `~/.config/taimux/trusted.json`). |
| **AI coding agent (MCP client)** | Untrusted / Constrained | Connects over stdio (`taimux mcp`) and invokes tools (`taimux_start`, `taimux_exec`, `taimux_send`, `taimux_kill`, etc.). May be prompt-injected or misconfigured. |
| **Repository / `.taimux.yaml`** | Untrusted by default | Arbitrary cloned repositories may contain malicious `.taimux.yaml` files attempting binary execution or sandbox downgrade. |
| **Other local OS users** | Untrusted | On multi-user Linux/macOS hosts, other users share `/tmp` and may attempt symlink or permission-squatting attacks. |

## Security Boundaries and Guarantees

### 1. Project Configuration Trust Gate & Monotonic Policy Merging
- Project-local `.taimux.yaml` / `.taimux.yml` files are **ignored by default** with a stderr notice until the human operator explicitly trusts the containing directory via `taimux trust <dir>` (manageable via `--list` and `--revoke`, stored as canonical symlink-resolved paths in `0600` `$XDG_CONFIG_HOME/taimux/trusted.json` / `~/.config/taimux/trusted.json`).
- Even inside a trusted directory, project configuration **cannot**:
  - Set executable paths (`tmux.binary` or `sandbox.custom_command`) — rejected with `policy_violation`.
  - Disable host-enabled sandboxing (`sandbox.enabled: true -> false`).
  - Re-enable network access when global config disables it (`sandbox.allow_network: false -> true`).
  - Downgrade containment (`sandbox.containment: full -> native`).
  - Expand `sandbox.writable_paths` outside the global writable set when global sandboxing is enabled.
  - Enable MCP opt-in flags (`mcp.allow_image_override`, `mcp.allow_kill_all`) or disable global `mcp.require_watcher` (`true -> false`; trusted project config may only tighten `false -> true`).

### 2. MCP Host Policy Ceiling
The MCP server treats host configuration as an upper bound (policy ceiling) that agent tool calls cannot weaken:
- `taimux_start` rejects `sandbox: false` when host `sandbox.enabled: true`, and rejects `containment: "native"` when host `sandbox.containment: "full"`, returning error code `policy_violation`.
- Agents may only tighten containment (`native -> full`).
- Container `image` overrides require explicit host opt-in (`mcp.allow_image_override: true`, default `false`).
- Namespace-wide termination (`taimux_kill` with `all: true`) requires explicit host opt-in (`mcp.allow_kill_all: true`, default `false`).
- When `mcp.require_watcher: true` is configured, sessions started via `taimux_start` enforce watcher gating (`exec`, `send`, `mouse`, and `job_submit` fail with `no_watcher` while no read-only watcher is attached).
- Both `taimux_list` and `taimux_capture` report each session's effective `protection` (`protected`, `unrestricted`, or `legacy_unverified`).

### 3. Owner-Verified Local State and Bootstrap Storage
- Session registries, sockets, recording indexes, and `zsh` `ZDOTDIR` no-history bootstrap shims live in owner-only (`0700`) per-UID directories verified for ownership, non-symlink status, and mode, with `os.OpenRoot` atomic `0600` writes. Unsafe pre-existing directories or symlinks fail closed.

### 4. Auditable Protection State
- `taimux doctor` (text and `--format json`) reports loaded global/project config paths, project trust status, effective sandbox policy, and effective MCP policy ceiling.
- `taimux start` reports the session's `protection` and `mode` (`native` / `full`).
- Watch mode (`taimux attach -w`) displays a protection badge (`SANDBOXED`, `UNRESTRICTED`, or `LEGACY`) in the status HUD on both native and full-containment paths.
- The unified session monitor (`taimux top` / `taimux monitor`) is strictly host-owned and read-only by default: it discovers only owner-verified (`0700`, non-symlink) local namespace registries, sanitizes live previews through a parsed 2D cell grid (blocking untrusted OSC 52/8, window-title, and raw cursor escapes), never executes helpers inside confined sessions, binds `Ctrl+K` emergency termination to each session's immutable session identity, and does **not** satisfy `--require-watcher` while passively polling (execution remains gated until the operator explicitly enters `attach -w`).

## Explicit Non-Goals

- **Cryptographic signing of `.taimux.yaml`**: Directory trust is path-based; executable keys are always forbidden and policy merges are strictly monotonic even in trusted directories.
- **Universal daemon cleanup on native macOS Seatbelt**: As documented in `README.md`, native macOS Seatbelt cleanup covers tracked processes in inherited OS sessions (including ordinary reparented children) and does not promise termination of descendants that create a new OS session outside tracked ownership. Full container containment (`--sandbox --containment full`) provides dedicated container-level teardown.
- **Post-launch host-user Unix sockets on shared-kernel Linux containers**: On macOS (`podman` VM), the VirtioFS/VM boundary prevents contained processes from connecting to host Unix domain sockets. On Linux (`podman`/`docker`), containers share the host kernel; `taimux` forbids mounting host runtime/socket directories (`/var/run`, `~/.docker`, etc.) and masks pre-existing Unix domain sockets (`S_IFSOCK`) under mounted workspace/writable paths with read-only `/dev/null` bind mounts at launch, but does not intercept new host-user-owned Unix sockets created inside a mounted workspace *after* container start.
- **Preventing a trusted human operator from overriding policy via CLI flags**: Local CLI flags are controlled by the human operator and retain precedence over YAML defaults.
