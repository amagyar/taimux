# Design

## Context

See `proposal.md` for the reproduced failures. `Client.run` always targets one `-L` socket; `Start` wraps only the pane command; `ConfigureWatchMode` embeds an unexpanded format in a shell command installed in the global root key table. Current tests check profile strings and key bindings, not actual confinement or keyboard-triggered termination.

## Goals / Non-Goals

**Goals:** enforce the same authority boundary for pane commands and server-launched commands; keep host-side lifecycle controls usable; retain exact-name operations across isolated endpoints; verify termination of tracked processes within the backend's declared cleanup scope.

**Non-Goals:** protecting a user from trusted unsandboxed processes under that user's account, general-purpose remote execution, or automatic migration of already-running shells. Native macOS termination does not guarantee cleanup of descendants that create a new OS session outside tracked ownership. A verified opt-in container/VM execution boundary belongs to `full-session-containment`; durable execution belongs to `durable-agent-runtime`.

## Decisions

### 1. Isolate each sandboxed session's complete tmux server

Launch a foreground tmux server under the selected driver with its own opaque endpoint and immutable session ID. All process-launching tmux commands inherit that server's policy. Unrestricted sessions can keep using the existing namespace server. A host-owned registry maps `(namespace, display name)` to session ID, endpoint, process identity, and policy version; create/update it under an interprocess lock with atomic replacement. Host control data must be inaccessible for modification from sandboxed descendants, even when the policy grants a broad temporary-directory write path. Registry and runtime parents use fixed owner-only locations under `/tmp`; protected policy excludes the registry and shared runtime parent while allowing only the session-local runtime directory.

This changes the existing single-physical-socket requirement intentionally: `--socket` remains the logical namespace. Centralize endpoint resolution so CLI, MCP, watch, recorder, and future controllers cannot accidentally use the unrestricted fallback server. Preserve `-f /dev/null` and manual geometry on every new endpoint.

Bind Send, Wait, Capture, and Mouse at their public entry points, just like Exec. Reuse the bound client for every command, polling iteration, and final capture. Resolving the display name afresh at each step allows an in-flight operation to follow a replacement session even when individual commands validate their own targets correctly.

Start the foreground server in a new OS session (`setsid`) so it has no controlling terminal inherited from the launching CLI. Merely placing it in a new process group leaves an orphaned background group on that terminal after the CLI exits; on macOS, attaching from the same terminal then fails when the server reads terminal input. Integration coverage must start and attach through the same real PTY.

Before creating the first pane, hard-link the bound Unix socket into the fixed owner-only namespace registry directory. Host clients use that protected alias while the server and pane retain the original session-local path. This pins the actual socket inode instead of relying on a check of an agent-writable pathname before a later connection. If socket hard-linking is unsupported, startup fails closed. Bound clients use tmux `-N` so server death between validation and connection cannot auto-start an unrestricted replacement. Device/inode, process birth identity, and immutable session identity are all checked; Linux birth identity also includes boot ID.

Alternative considered: deny only the current server socket while preserving shell-side `tmux wait-for`. That conflicts with today's completion protocol and leaves other privileged tmux servers as escape routes. Sandboxing the server makes its own raw control interface unable to increase authority.

### 2. Treat access to less restricted control sockets as authority

Server confinement alone is insufficient if a pane can address an unrestricted server. Native driver launchers must deny local Unix-domain connections except the session's explicitly allowed local transports and hide foreign control endpoints. Seatbelt denies outbound local sockets independently of the external-network flag, including the server's own control path. Its ENOENT denial allows the initial listener bootstrap. Only host clients can use the control transport, preventing confined code from requesting host-client execution through detach commands. Bubblewrap uses private runtime/temp views, process isolation, and explicit control mounts; writable-path overlays must not re-expose host runtime sockets or host process views. A backend that cannot enforce local endpoint isolation in a requested configuration fails closed. The implemented Bubblewrap backend also inherits a seccomp filter denying `connect` and socket/socketpair families/types that permit connectionless traffic to foreign services; it returns ENOENT so tmux's initial socket probe reaches its server-start path. The filter also rejects async socket APIs that could avoid those syscall checks. Host clients remain outside that filter, and protected exec completion is relayed from a session-local file to the host's existing wait channel. This is a transport adaptation, not durable jobs. Linux network-enabled protection is rejected until a verified local-socket boundary can coexist with permitted external connections.

`allow_network: false` denies external connections, with the session-local control channel reserved for host clients; `true` does not authorize foreign local process-control sockets. Test both explicit `-S` paths and ordinary `-L` discovery. Docker must run the complete server in an image containing tmux and the requested shell, exposing only its dedicated control transport. Custom wrappers are unsupported for protected sessions until they implement the complete server/control-isolation contract; never silently claim a prefix alone is protection. Docker performs an image tmux/requested-command prerequisite check when installed but still rejects startup because its complete-server host transport has not been verified; passing the image check does not enable it.

Alternative considered: trust an `Available()` executable check. That proves installation, not the promised boundary. Backend conformance tests and actual launch failures determine support.

### 3. Give each watch client an explicit termination target

Create a key table per immutable session, assigned only to that session's read-only watch clients, using the read-only-permitted detach command to invoke a narrowly scoped internal termination helper. Sharing this table among viewers of the same target preserves client-specific behavior without a global root binding. Pass an immutable session ID and namespace as shell-quoted literal arguments; resolve its endpoint through the registry. Do not embed a late-expanded `#{session_name}` string. Install this table only on the registered watch client, preserving interactive clients' normal Ctrl+K and ordinary detach behavior.

Watchers attach to a private grouped tmux session sharing the original windows and panes. That view has its own default watch key table and disabled built-in prefixes, so Ctrl+B can use the explicit watch prefix table and cancellation always returns to watch controls. The original interactive session keeps its options and bindings. Mark the view with its immutable source tmux ID, exclude it from public session listings, verify source ownership before removing it, and remove it only after its last viewer detaches or its source is killed. Serialize view creation and cleanup under the namespace lock. The host helper always targets the original registered session identity.

The helper discovers and freezes tracked processes within the backend's cleanup scope, terminates them, and verifies disappearance of recorded process identities, avoiding PID-reuse mistakes. Captured server birth identity distinguishes an already-ended target from a missing registry entry; missing control metadata alone cannot produce a success report. Report failures honestly. Multiple viewers can reference the same session ID; removing one viewer must not remove another viewer's bindings or HUD. Recognized legacy root bindings are removed without altering unrelated user bindings, and existing read-only viewers are assigned the correct watch table. An already-ended target with no remaining tracked processes is an idempotent successful terminal state. This termination path does not wait on normal pane mutation locks or MCP request queues. Protected termination uses recorded host process ownership directly and does not require a responsive tmux server or a successful capture/list call; namespace kill stops registered protected scopes before making ordinary server-list requests.

The verification follow-up adds persisted process-ownership metadata before publishing a new protected session. On macOS this records the server and initial pane OS sessions and their leaders' birth identities; enumerating their members retains ordinary background children after intermediate parents exit. Linux records the isolated PID namespace and a host-visible member identity; namespace membership remains discoverable during launcher shutdown instead of assuming launcher disappearance means all children have stopped. Freeze discovery retains every already-observed identity across passes.

**Accepted boundary decision:** the user agreed to keep native Seatbelt as the macOS default with an explicit cleanup limit. macOS descendants can fork and call `setsid()` before reparenting, leaving the recorded OS sessions; that behavior is outside native termination guarantees. Surviving descendants retain their inherited sandbox policy. Ctrl+K means stopping the exact session and its tracked processes, and ordinary reparenting remains covered. This decision narrows the termination promise only; filesystem/network enforcement and failure reporting for tracked processes stay required. Full daemon cleanup is a separate opt-in capability planned in `full-session-containment`, which must reject unavailable or unverified backends without falling back to native mode. C1 is closed against this user-approved native contract; universal daemon cleanup has not been implemented or verified.

Alternative considered: fix string expansion but keep one global root binding. That still affects interactive users and couples unrelated watchers.

## Risks / Trade-offs

- [Extra server processes and registry state] → Use one server only for each sandboxed session; reap stale records using endpoint and process identity checks.
- [Platform differences in local-socket confinement] → Exercise native macOS and Linux escape tests; mark unverified driver/configuration combinations unsupported instead of broadening policy. This is a release acceptance gate, not a deferrable design choice.
- [Custom/Docker compatibility changes] → Explain required driver capabilities in doctor and migration documentation; preserve ordinary unsandboxed use.
- [Ordinary background descendants surviving a pane] → Retain backend ownership across parent exit and test actual child disappearance rather than checking only `has-session`.
- [macOS daemons leaving inherited OS sessions] → Disclose the accepted native cleanup limit and track verified full daemon cleanup separately in `full-session-containment`.

## Migration Plan

1. Land the watch fix and real PTY regression first; it does not depend on endpoint isolation.
2. Add versioned registry/routing, then native server confinement and backend checks. Reconcile legacy socket sessions without labeling old pane-only sandboxes as protected.
3. Update namespace-level list/kill/attach/doctor and all internal callers. Require restart for old sandboxed sessions; preserve read-only diagnostics and explicit kill for them.
4. Validate on macOS and Linux before enabling a protected backend. Rollback can restore the former binary for ordinary sessions, but must not silently recreate protected sessions under the old policy.

## Review Coverage

Owns finding 1 (sandbox escape) and finding 2 (emergency kill). Exports stable session identity and endpoint resolution for the runtime and recorder changes. Does not own recording path deletion, which is fixed independently in `reliable-session-recording`.
