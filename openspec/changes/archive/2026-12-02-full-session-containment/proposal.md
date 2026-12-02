# Proposal

## Why

Native macOS cleanup intentionally covers inherited OS sessions; a descendant that creates a new OS session can survive while retaining its sandbox restrictions. Some automated workloads need a stronger, verified termination guarantee that includes daemonized descendants without changing the default local development workflow.

## What Changes

- Add an explicitly selected full-containment execution mode backed by a dedicated Linux container per session, using an installed container runtime and its VM on macOS.
- Keep native Seatbelt/Bubblewrap selection as the default. Reject a full-containment request when the required runtime, image, policy configuration, or host control transport is unavailable or unverified; never downgrade that request to native execution.
- Run the complete tmux server, panes, management clients, and agent-created descendants inside the owned execution environment. Preserve configured filesystem/network restrictions and keep runtime administration inaccessible to contained code.
- Route CLI/MCP operations through an immutable runtime identity and a transport abstraction; host socket hard links and host PIDs are not portable control mechanisms across a VM boundary.
- Keep Ctrl+K under host control when watching a contained session, and verify teardown of the owned execution environment before reporting full termination.
- Report execution mode and termination scope in session metadata, doctor output, help, and documentation. Require conformance tests for each advertised runtime/platform combination.

## Capabilities

### New Capabilities

- `session-containment`: Explicit full-containment selection, runtime ownership, isolated control transport, daemon-inclusive teardown, and honest capability reporting.

### Modified Capabilities

None. This capability adds an optional stronger execution boundary to the scoped native lifecycle contract established by `secure-session-control`.

## Impact

Depends on `secure-session-control` and its agreed native cleanup scope. Affects sandbox configuration, tmux transport dispatch, the host registry, CLI/MCP lifecycle handling, interactive/watch attachment, exec completion, recorder transport, diagnostics, and native conformance CI. Full mode requires a verified Podman/Docker-compatible runtime and a Linux image containing tmux and the requested tools. Existing native users gain no container dependency. Durable jobs and recording storage remain owned by their existing changes.
