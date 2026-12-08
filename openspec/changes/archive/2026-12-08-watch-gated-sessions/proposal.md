# Proposal

## Why

Watch mode currently has three gaps against taimux's safety mission (`REVIEW.md` findings `F5`, `F6`, and §3 UX gaps):
1. Agent-controlled escape sequences (notably OSC 52 clipboard writes and OSC 8 hyperlinks) can reach the human watcher's terminal.
2. Nothing ties agent execution to an active human watcher — MCP-started sessions run unobserved by default and neither `ls` nor `capture` reports watcher count (`hasReadOnlyWatchers` exists only as test-only code).
3. On the native watch path, `detach-client -E` detaches *before* `__watch-kill` runs, so if emergency termination fails, the human is kicked out while the session stays alive.

## What Changes

- Harden watch-mode terminal output against agent-controlled escape sequences (`F5`):
  - Disable `set-clipboard` (and `allow-set-clipboard` where supported) and `allow-passthrough` on the grouped watch session for native watch mode.
  - Filter OSC 52 (clipboard) and OSC 8 (hyperlink) sequences in the host-owned contained watch PTY output proxy (`internal/tmux/contained_attach.go`).
- Improve native emergency kill failure UX:
  - When `__watch-kill` fails on the native path, report the failure and re-attach the watcher (`taimux attach -w`) instead of leaving the human detached from a still-running session (matching contained watch mode).
- Add watcher-gated execution and watcher visibility (`F6`):
  - Add `--require-watcher` on `taimux start` and `mcp.require_watcher` in config; when enabled on a session, `exec`, `send`, and `job_submit` fail with error code `no_watcher` while no read-only human watcher is attached.
  - Expose active read-only watcher count (`watchers`) in `ls` (`taimux_list`) and `capture` (`taimux_capture`) output.

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-management`: Modify "Human watch mode with emergency kill switch" to block OSC 52/8 escape sequences to watchers and re-attach on native emergency-kill failure; add "Watcher-gated execution" requirement covering `--require-watcher` / `mcp.require_watcher`, `no_watcher` rejection, and `watchers` count reporting.

## Impact

- `internal/tmux/watch.go`: Configure `set-clipboard off` / `allow-passthrough off`, expose `WatcherCount(ctx, name)`, and re-exec `attach -w` on native `__watch-kill` failure.
- `internal/tmux/contained_attach.go`: Streaming OSC 52 / OSC 8 output filter on the contained watch PTY proxy and watcher tracking for contained sessions.
- `internal/tmux/registry.go` / `internal/tmux/session.go`: Persist `RequireWatcher` on session record and populate `Watchers` count on `SessionInfo`.
- `internal/app/`: Enforce `no_watcher` gate on `Exec`, `Send`, and `Submit` when `RequireWatcher` is set, and include `watchers` in `Capture` metadata.
- `internal/config/` & `cmd/taimux/`: Add `mcp.require_watcher` config field and `--require-watcher` CLI flag.
