# Tasks

## 1. Send `--enter-delay`

- [x] 1.1 Add `EnterDelay time.Duration` to `tmux.SendOptions`, validate `EnterDelay >= 0` in `internal/app/validation.go` before terminal side effects, and add context-aware delay between payload injection and `Enter` in `tmux.Client.Send`; verify with unit tests confirming delay timing, context cancellation, and negative-delay rejection.
- [x] 1.2 Expose `--enter-delay` on `taimux send`, `enter_delay` on MCP `taimux_send`, and include `enter_delay` in recorded `send` event summaries; verify with CLI and MCP tests.

## 2. Pattern Disappearance Waiting (`--wait-for-gone`)

- [x] 2.1 Add `WaitForGone string` to `SendOptions`, `WaitOptions`, `CaptureOptions`, and `MouseOptions`, pre-validate regex compilation in `internal/app/validation.go`, and enforce `!gonePattern.MatchString(snap.Text)` in `tmux.Client.Capture`'s poll loop (composable with `--settle`, `--wait-for`, and `--wait-for-new`); verify with unit and integration tests covering spinner disappearance, timeout, and invalid regex rejection before side effects.
- [x] 2.2 Expose `--wait-for-gone` on `send`, `wait`, `capture`, `click`, and `scroll` CLI commands and `wait_for_gone` on corresponding MCP tools, plus include it in recorded `send`/`wait` summaries; verify with CLI and MCP tests.

## 3. Capture Noise Reduction (`--trim` & Text-Level `--region`)

- [x] 3.1 Implement viewport text cropping for `--region col,row,w,h` (cell-width-aware column slicing with bounds validation, rejecting `--region` + `--scrollback` or `--cursor`) and `--trim` line filtering (dropping blank and box-drawing/separator-only lines) in `internal/tmux/` or `internal/app/snapshots.go`; verify with unit tests covering box-drawing borders, wide Unicode characters, side-panel cropping, and pagination metadata.
- [x] 3.2 Allow `--region` on `taimux capture` without requiring `--screenshot`, add `--trim` to `taimux capture`, and expose `trim` and text-level `region` on MCP `taimux_capture` (updating `ValidateContinuation` to reject `--trim` / `--region` on `--cursor` continuations); verify with CLI and MCP tests.

## 4. Regex-Targeted Clicking (`click --match`)

- [x] 4.1 Implement viewport regex match resolution (`Match`, `MatchIndex`, `OffsetCol`, `OffsetRow`) in `tmux.Client.Mouse` using terminal cell-width column calculation under the session mutation lock, rejecting conflicting coordinate + match inputs or out-of-bounds/unmatched targets before injecting SGR events; verify with unit and integration tests including multiple matches, offsets, and Unicode prefixes.
- [x] 4.2 Expose `--match`, `--index`, and `--offset` on `taimux click` (making positional `<col> <row>` optional when `--match` is set) and `match`, `match_index`, `offset_col`, `offset_row` on MCP `taimux_mouse`; verify with CLI and MCP tests.
- [x] 4.3 Document `--enter-delay`, `--wait-for-gone`, `--trim`, text-level `--region`, `click --match`, and existing `cursor_x`/`cursor_y`/`cursor_visible` JSON fields in `README.md`, and run `go test ./...` to confirm the full test suite passes.
