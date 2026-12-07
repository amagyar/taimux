# Proposal

## Why

When a program running inside a `taimux` session exits unexpectedly, agents currently lose time diagnosing it for two coupled reasons:
1. Without `remain-on-exit`, the pane and its final error screen disappear immediately when the process exits, forcing workarounds like appending `; sleep 3600` to every `--cmd`.
2. Even when a pane lingers or after a session ends, `wait` and `capture` do not surface pane-exit status (`pane_dead` / `pane_dead_status`) or recorded `session_exit` events, so a dead session looks alive until a later `send` fails with a raw tmux error like `"no server running"`.

## What Changes

- Add `--keep` to `taimux start` (and `keep: true` on MCP `taimux_start`) to configure tmux `remain-on-exit on` on the session pane so the final screen remains inspectable after the foreground command exits until `taimux kill` removes the session.
- Query and expose pane exit state (`pane_dead`, `exit_code`) in `CaptureResult` and `SessionInfo` (`taimux ls` and `taimux capture --format json`), with clear human-readable exit status in text output.
- Detect exited panes and ended sessions across interaction commands:
  - Interactive mutations (`send`, `click`, `scroll`) fail immediately with a structured `session_ended` error (`session "<name>" ended (exit N)`) when targeting a dead pane instead of injecting into a dead pane or surfacing raw tmux errors.
  - Synchronization waits (`wait`, `capture --settle/--wait-for/--wait-for-new`, and post-action waits) stop polling immediately when the pane dies mid-wait, returning the final captured screen alongside the `session_ended` error.
  - Plain `capture` on a `--keep` dead pane succeeds and returns the preserved final screen with `pane_dead: true` and `exit_code: N` (plus a clear status notice in text mode).
  - When a non-`--keep` session has already vanished and a flight recording for that session records `session_exit`, surface an actionable `session_ended` message instead of a raw `no server running` or generic missing-session error.

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-management`: Add optional `--keep` (`remain-on-exit`) lifecycle mode on `start` and surface exited-pane state (`pane_dead`, `exit_code`) in `ls`.
- `agent-interaction`: Surface pane exit state in `capture`, terminate waits immediately when a pane exits, and fail mutations cleanly with `session_ended` (including recording-backed post-exit context when a non-`--keep` session has already exited).
- `mcp-server`: Expose `keep` on `taimux_start` and return `pane_dead` / `exit_code` metadata and `session_ended` errors consistently across MCP tools.

## Impact

- `internal/tmux/lifecycle.go`, `internal/tmux/session.go`, `internal/tmux/send.go`, `internal/tmux/mouse.go`: `StartOptions.Keep`, `remain-on-exit on`, `#{pane_dead}` / `#{pane_dead_status}` metadata querying, `CaptureResult` & `SessionInfo` fields, dead-pane checks in `Send`, `Wait`, `Capture`, `Mouse`.
- `internal/app/service.go`, `internal/app/recording.go`: `session_ended` error classification, recording `session_exit` fallback lookup when a session disappears without `--keep`.
- `cmd/taimux/main.go`, `internal/mcp/`: CLI `--keep` flag on `start`, text/JSON exit-state formatting on `ls` and `capture`, and MCP `taimux_start` schema update.
