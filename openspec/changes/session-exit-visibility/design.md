# Design

## Context

See `proposal.md` for motivation. Currently:
- `tmux.Client.Start` creates a session without setting `remain-on-exit`, so tmux tears down the pane and session as soon as the initial command exits.
- `tmux.Client.queryPaneMetadata` in `internal/tmux/send.go` queries 8 format variables (`pane_id`, `pane_width`, `pane_height`, `cursor_x`, `cursor_y`, `cursor_flag`, `pane_current_command`, `history_size`), omitting `#{pane_dead}` and `#{pane_dead_status}`.
- `tmux.Client.Capture` wait loops only abort on timeout or `captureSnapshot` error, so a dead pane (under `remain-on-exit` or lingering briefly) appears as an unchanged screen and satisfies `--settle` or times out `--wait-for`.
- When a non-kept session exits, `HasSession` returns false and callers see `session "<name>" does not exist` or raw tmux `no server running` even when a flight recording already logged `session_exit`.

## Goals / Non-Goals

**Goals:**
- Support `--keep` (`remain-on-exit on`) on `start` across CLI, MCP, native, and contained sessions.
- Query and propagate `pane_dead` and `exit_code` (pointer `*int` or `omitempty` when alive) on `CaptureResult` and `SessionInfo`.
- Define a typed `ErrSessionEnded` (mapped to application error code `session_ended`) used uniformly by `send`, `click`, `scroll`, `wait`, and `capture`.
- Fall back to recording `session_exit` detection when a session is no longer present in tmux.

**Non-Goals:**
- Changing the default behavior of `taimux start` when `--keep` is omitted (sessions continue to exit and clean up automatically by default).
- Automatic respawning of dead panes (`tmux respawn-pane`).
- Changing flight recorder event schemas beyond recording `session_exit` cleanly when a `--keep` pane transitions to dead.

## Decisions

1. **Apply `remain-on-exit on` at pane/window level during `Start`**
   - When `StartOptions.Keep` is true, run `set-option -t <target> remain-on-exit on` immediately after `new-session` (in both native and contained start paths) so the pane stays alive after command exit.
   - *Alternative considered*: Setting `remain-on-exit` globally on the tmux server socket. Rejected because one namespace socket can host both `--keep` and normal sessions.

2. **Extend `queryPaneMetadata` with `#{pane_dead}` and `#{pane_dead_status}`**
   - Append `#{pane_dead}` (`"1"` when dead) and `#{pane_dead_status}` (integer exit status, or signal-derived status in tmux >= 3.2) to the single `display-message -p` call in `queryPaneMetadata` and in `List`.
   - Zero extra tmux round-trips per capture/poll.
   - Represent exit status as `*int` (`ExitCode *int` with `json:"exit_code,omitempty"`) alongside `PaneDead bool` (`json:"pane_dead,omitempty"`) so exit code `0` is distinguishable from "still alive / unknown".

3. **Behavior matrix for dead panes**
   - **`capture` (no wait flags)**: Succeeds and returns the preserved final screen with `pane_dead: true` and `exit_code`. In CLI text mode, print a footer line `[session "<name>" ended (exit N)]` to stderr (or stdout marker consistent with `[screenshot: ...]`) so scripts reading stdout or agents reading combined output immediately see the exit state.
   - **`capture` (with `--settle`, `--wait-for`, `--wait-for-new`) & `wait`**: Check `snap.PaneDead` on every poll iteration (and before sleeping for `--for`). If dead (or if the session disappears mid-wait), abort immediately and return `(lastSnap, ErrSessionEnded)` so callers get both the error and the final screen.
   - **`send`, `click`, `scroll`**: Check pane liveness before injecting keys/mouse events. If `pane_dead`, fail immediately with `ErrSessionEnded` without injecting anything.
   - **Flight recorder sampler**: Treat `pane_dead == true` as session exit for recording `session_exit` (once) even while the `--keep` pane remains open for inspection, so `taimux log` shows `session_exit` promptly.

4. **Post-exit fallback when a non-`--keep` session has vanished**
   - In `internal/app/service.go`, when `session_not_found` / tmux server-gone occurs for `Capture`, `Wait`, `Send`, `Click`, or `Scroll`, check whether a recording for that session exists (using the configured recording dir / index) and ends with `session_exit` (not `kill`). If so, return `&app.Error{Code: "session_ended", Message: ...}` instead of raw `no server running` or generic `session_not_found`.
   - Keep this check read-only and best-effort so it never masks real errors or slows down healthy calls.

## Risks / Trade-offs

- **Risk**: `pane_dead_status` may be empty on older tmux builds or when killed by signal without a numeric code → **Mitigation**: Parse `pane_dead_status` defensively; if empty while `pane_dead == "1"`, still set `PaneDead = true`, leave `ExitCode = nil`, and format the message as `session "<name>" ended`.
- **Risk**: `--keep` sessions linger indefinitely if an agent forgets to call `kill` → **Mitigation**: `--keep` is opt-in; `taimux ls` clearly marks dead panes as exited, and `taimux kill` / `taimux kill --all` cleans them up identically to live sessions.
- **Risk**: Race between `new-session` and `set-option remain-on-exit on` for very fast-exiting commands (e.g., `sh -c 'exit 1'`) → **Mitigation**: Set `remain-on-exit on` via `set-option -s` / pre-session option or pass `-e` / create the pane with `set-option` immediately; even better, pass `remain-on-exit` via `tmux new-session` followed by `set-option` OR set `set-option -g remain-on-exit on` only on dedicated per-session sockets, and on shared sockets set it via `tmux -f` / `new-session` hook or `set-option` before exec when wrapping `--cmd`. Document and test fast-exiting commands (`exit 1`) explicitly.
