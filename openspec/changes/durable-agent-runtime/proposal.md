# Proposal

## Why

The review reproduced lost queued commands after timeouts, lost results after scrollback overflow, and MCP pings blocked behind a long-running call. CLI and MCP currently invoke terminal primitives directly, leaving no durable owner for commands after a caller stops waiting.

## What Changes

- Introduce a persistent controller per session, shared by CLI and MCP, that serializes pane mutations and owns command resources beyond individual request lifetimes.
- Persist command IDs, lifecycle state, output, and exit status independently of terminal scrollback; provide submit, status, incremental output, wait, and cancel operations.
- Keep synchronous `exec` as a submit-and-wait convenience, with bounded output and resumable timeout results.
- Read MCP input continuously, dispatch bounded concurrent requests, handle cancellation notifications, and keep kill/status/capture responsive while a job runs.
- Add explicit literal-text input alongside existing named-key input, with validation before terminal side effects.
- **BREAKING**: Overlapping shell execution or unrelated input while a shell job owns the pane returns a structured busy error instead of entering the terminal's implicit input queue. JSON CLI `exec` adopts the same command exit status as text mode.

## Capabilities

### New Capabilities

- `command-jobs`: Durable session command identity, execution state, bounded incremental output, cancellation, and recovery.

### Modified Capabilities

- `agent-interaction`: Replace scrollback-marker execution with durable results and define mutation ownership and literal text semantics.
- `mcp-server`: Add job tools and cancellation-aware concurrent dispatch while retaining existing tool names.

## Impact

Touches `internal/tmux/exec.go`, input dispatch, a shared application service/controller, `cmd/taimux/main.go`, `internal/mcp`, configuration defaults, documentation, and integration tests. Builds on the endpoint/policy identity in `secure-session-control`; it must never move execution outside that policy. The shared service exposes lifecycle hooks consumed by `reliable-session-recording`. Unicode rendering and capture paging belong to `accurate-terminal-capture`.
