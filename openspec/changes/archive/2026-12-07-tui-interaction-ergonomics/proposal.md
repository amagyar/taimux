# Proposal

## Why

Driving modern full-screen TUIs (such as `opencode`) via `taimux` surfaced four recurring interaction rough edges that force brittle workarounds:
1. `send --enter` dispatches literal text and `Enter` back-to-back, which paste-detecting TUIs coalesce into a single paste without submitting.
2. Text captures include full-screen box borders, blank padding, and side panels (`--region` currently crops PNG screenshots only), forcing agents to pipe captures through `grep`.
3. Clicking a TUI element (such as an unfocused input box) requires manually searching captured text to calculate `(col, row)` coordinates, even when the hardware cursor is hidden or focused elsewhere.
4. Relying on `--settle` alone breaks when a slow model thinks quietly longer than the settle window; waiting for a transient indicator (e.g., a spinner or `"Thinking"`) to disappear is more reliable than waiting for stillness.

## What Changes

- Add `--enter-delay <duration>` to `taimux send` (and `enter_delay` on MCP `taimux_send`) to insert a configurable pause between transmitting the text/keys payload and sending `Enter`.
- Add `--wait-for-gone <regex>` to `send`, `wait`, `capture`, `click`, and `scroll` (and `wait_for_gone` on MCP tools) so callers can block until a regex no longer matches the viewport, composable with `--settle`, `--wait-for`, `--wait-for-new`, and `--timeout`.
- Add `--trim` to `taimux capture` (and `trim` on MCP `taimux_capture`) to drop blank lines and pure box-drawing/border-only lines from captured text, and extend `--region col,row,w,h` to crop captured text (in addition to PNG screenshots) when specified.
- Add regex-targeted clicking via `taimux click <name> --match <regex>` (with optional `--index <n>` and `--offset <dx,dy>`, plus matching fields on MCP `taimux_mouse`) so agents can click matched text directly without computing coordinates manually.

## Capabilities

### New Capabilities

### Modified Capabilities
- `agent-interaction`: Add `--enter-delay` on `send`, `--wait-for-gone` across synchronization commands, `--trim` and text-level `--region` cropping on `capture`, and `--match` regex targeting on `click`.
- `mcp-server`: Expose `enter_delay`, `wait_for_gone`, `trim`, text-level `region`, and regex-targeted mouse `match` parameters across `taimux_send`, `taimux_wait`, `taimux_capture`, and `taimux_mouse`.

## Impact

- `internal/tmux/send.go`, `internal/tmux/mouse.go`: `SendOptions.EnterDelay`, `WaitForGone` in `SendOptions`/`WaitOptions`/`CaptureOptions`/`MouseOptions`, viewport text region cropping & line trimming helpers, regex match-to-cell resolution for `Click`.
- `internal/app/validation.go`, `internal/app/snapshots.go`, `internal/app/service.go`, `internal/app/recording.go`: Validation of `--enter-delay`, `--wait-for-gone`, `--region`, `--trim`, and `--match` before terminal side effects; recording summary enrichment.
- `cmd/taimux/main.go`, `internal/mcp/`: CLI flags and MCP tool schemas/handlers for all four ergonomic additions.
