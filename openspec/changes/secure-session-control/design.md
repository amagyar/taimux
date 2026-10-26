# Design

## Context

See `proposal.md` for the reproduced failures. `Client.run` always targets one `-L` socket; `Start` wraps only the pane command; `ConfigureWatchMode` embeds an unexpanded format in a shell command installed in the global root key table. Current tests check profile strings and key bindings, not actual confinement or keyboard-triggered termination.

## Goals / Non-Goals

**Goals:** enforce the same authority boundary for pane commands and server-launched commands; keep host-side lifecycle controls usable; retain exact-name operations across isolated endpoints; verify termination rather than equating detach with kill.

**Non-Goals:** protecting a user from trusted unsandboxed processes under that user's account, general-purpose remote execution, or automatic migration of already-running shells. Durable execution belongs to `durable-agent-runtime`.

## Decisions

### 1. Isolate each sandboxed session's complete tmux server

Launch a foreground tmux server under the selected driver with its own opaque endpoint and immutable session ID. All process-launching tmux commands inherit that server's policy. Unrestricted sessions can keep using the existing namespace server. A host-owned registry maps `(namespace, display name)` to session ID, endpoint, process identity, and policy version; create/update it under an interprocess lock with atomic replacement. Host control data must be inaccessible for modification from sandboxed descendants, even when the policy grants a broad temporary-directory write path.

This changes the existing single-physical-socket requirement intentionally: `--socket` remains the logical namespace. Centralize endpoint resolution so CLI, MCP, watch, recorder, and future controllers cannot accidentally use the unrestricted fallback server. Preserve `-f /dev/null` and manual geometry on every new endpoint.

Alternative considered: deny only the current server socket while preserving shell-side `tmux wait-for`. That conflicts with today's completion protocol and leaves other privileged tmux servers as escape routes. Sandboxing the server makes its own raw control interface unable to increase authority.

### 2. Treat access to less restricted control sockets as authority

Server confinement alone is insufficient if a pane can address an unrestricted server. Native driver launchers must deny local Unix-domain connections except the session's explicitly allowed local transports and hide foreign control endpoints. Seatbelt applies a local-socket allowlist independent of the external-network flag. Bubblewrap uses private runtime/temp views, process isolation, and explicit control mounts; writable-path overlays must not re-expose host runtime sockets or host process views. A backend that cannot enforce local endpoint isolation in a requested configuration fails closed.

`allow_network: false` denies external connections, with only the session-local control channel allowed; `true` does not authorize foreign local process-control sockets. Test both explicit `-S` paths and ordinary `-L` discovery. Docker must run the complete server in an image containing tmux and the requested shell, exposing only its dedicated control transport. Custom wrappers are unsupported for protected sessions until they implement the complete server/control-isolation contract; never silently claim a prefix alone is protection.

Alternative considered: trust an `Available()` executable check. That proves installation, not the promised boundary. Backend conformance tests and actual launch failures determine support.

### 3. Give each watch client an explicit termination target

Create a per-watch-client key table using the read-only-permitted detach command to invoke a narrowly scoped internal termination helper. Pass an immutable session ID and namespace as shell-quoted literal arguments; resolve its endpoint through the registry. Do not embed a late-expanded `#{session_name}` string. Install this table only on the registered watch client, preserving interactive clients' normal Ctrl+K and ordinary detach behavior.

The helper terminates the session's managed server/process group and verifies disappearance of its recorded process identity, avoiding PID-reuse mistakes. Report failures honestly. Multiple viewers can reference the same session ID; removing one viewer must not remove another viewer's bindings or HUD. An already-ended session is an idempotent successful terminal state. This termination path does not wait on normal pane mutation locks or MCP request queues.

Alternative considered: fix string expansion but keep one global root binding. That still affects interactive users and couples unrelated watchers.

## Risks / Trade-offs

- [Extra server processes and registry state] → Use one server only for each sandboxed session; reap stale records using endpoint and process identity checks.
- [Platform differences in local-socket confinement] → Exercise native macOS and Linux escape tests; mark unverified driver/configuration combinations unsupported instead of broadening policy. This is a release acceptance gate, not a deferrable design choice.
- [Custom/Docker compatibility changes] → Explain required driver capabilities in doctor and migration documentation; preserve ordinary unsandboxed use.
- [Detached background descendants surviving a pane] → Manage the full server sandbox/process tree with backend-appropriate termination, and test a background child rather than checking only `has-session`.

## Migration Plan

1. Land the watch fix and real PTY regression first; it does not depend on endpoint isolation.
2. Add versioned registry/routing, then native server confinement and backend checks. Reconcile legacy socket sessions without labeling old pane-only sandboxes as protected.
3. Update namespace-level list/kill/attach/doctor and all internal callers. Require restart for old sandboxed sessions; preserve read-only diagnostics and explicit kill for them.
4. Validate on macOS and Linux before enabling a protected backend. Rollback can restore the former binary for ordinary sessions, but must not silently recreate protected sessions under the old policy.

## Review Coverage

Owns finding 1 (sandbox escape) and finding 2 (emergency kill). Exports stable session identity and endpoint resolution for the runtime and recorder changes. Does not own recording path deletion, which is fixed independently in `reliable-session-recording`.
