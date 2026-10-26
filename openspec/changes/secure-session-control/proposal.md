# Proposal

## Why

The review reproduced an unauthorized file write through the unrestricted tmux server from a sandboxed pane, and Ctrl+K detached a watcher without stopping its session. Both defects invalidate advertised controls over agent execution.

## What Changes

- Constrain tmux server execution and pane descendants to the session policy, prevent access to less restricted tmux control endpoints, and fail closed when a driver cannot provide this boundary.
- Route sandboxed sessions through policy-isolated server endpoints while preserving the logical namespace selected by `--socket` and the default isolation from personal tmux.
- Resolve the watched session before detaching and terminate its exact session and process tree; scope the emergency binding to watch clients.
- Verify actual filesystem denial, network policy, cross-session isolation, and real keyboard-triggered termination on macOS and Linux.
- **BREAKING**: Raw `tmux -L taimux` is no longer a complete discovery mechanism for sandboxed sessions. Existing sandboxed sessions must be restarted to obtain the corrected boundary; they must not be silently reported as protected.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `sandbox-and-config`: Enforce policy on server-mediated execution as well as pane processes, with explicit unsupported-driver errors.
- `session-management`: Preserve namespace-level lifecycle operations across isolated endpoints and make emergency termination effective and client-specific.

## Impact

Touches `internal/sandbox`, tmux client routing, session startup/termination, watch attachment, diagnostics, CLI/MCP lifecycle handlers, and platform integration tests. Runtime endpoint identity is the integration contract used by `durable-agent-runtime`; this change does not implement durable jobs or recording storage. No implicit policy broadening or unrestricted fallback is allowed.
