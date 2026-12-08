# Tasks

## 1. Watch-Mode Escape-Sequence Hardening (F5)

- [x] 1.1 Configure `set-clipboard off` (and `allow-passthrough off` / `allow-set-clipboard off` when supported by tmux version) on watch setup in `internal/tmux/watch.go`; verify with a test in `internal/tmux/watch_test.go` that tmux options are applied cleanly without breaking interactive clients.
- [x] 1.2 Implement a streaming `oscSanitizingWriter` in `internal/tmux/contained_attach.go` that strips OSC 52 and OSC 8 sequences (terminated by BEL or ST, including across split buffer reads) on the contained watch proxy output path; verify with unit tests in `internal/tmux/contained_attach_test.go` covering split chunks, nested/malformed OSC, and normal ANSI passthrough.

## 2. Native Emergency-Kill Failure Re-Attach

- [x] 2.1 Update the native `detach-client -E` command in `internal/tmux/watch.go` so a non-zero `__watch-kill` prints the actionable failure to stderr and re-execs `attach -w` for the session; verify with an integration test in `internal/tmux/watch_test.go` simulating a failed emergency kill.

## 3. Watcher Counting and Watcher-Gated Execution (F6)

- [x] 3.1 Replace unused `hasReadOnlyWatchers` with `WatcherCount(ctx, name)` in `internal/tmux/watch.go` (covering both native grouped watch clients and `flock`-backed host watcher tracking for contained sessions) and populate `Watchers` on `SessionInfo` (`ls` / `taimux_list`) and `CaptureResult` (`capture` / `taimux_capture`); verify with tests in `internal/tmux/` and `internal/mcp/`.
- [x] 3.2 Add `--require-watcher` to `taimux start` (`cmd/taimux/main.go`), `mcp.require_watcher` to `internal/config/config.go`, persist `RequireWatcher` in `sessionRecord` (`internal/tmux/registry.go`), and reject `Exec`, `Send`, and `Submit` in `internal/app/` with error code `no_watcher` when `Watchers == 0`; verify with end-to-end tests covering unwatched rejection and watched success.
