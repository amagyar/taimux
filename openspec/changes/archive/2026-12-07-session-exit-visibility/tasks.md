# Tasks

## 1. Retain Exited Panes (`--keep` / `remain-on-exit`)

- [x] 1.1 Add `Keep bool` to `tmux.StartOptions` and enable `remain-on-exit on` on the session pane during `Client.Start` (covering native and contained start paths, avoiding fast-exit races); verify with a unit/integration test starting `sh -c 'echo boom; exit 7'` with `Keep: true` and asserting the session remains queryable with `boom` still captured.
- [x] 1.2 Extend `SessionInfo` and `Client.List` to query `#{pane_dead}` and `#{pane_dead_status}` (`PaneDead bool`, `ExitCode *int`); verify `List` reports `PaneDead: true` and `ExitCode: 7` for an exited `--keep` session and omits them for live sessions, and verify `Kill` removes the dead session cleanly.

## 2. Dead-Pane & Ended-Session Detection

- [x] 2.1 Add `PaneDead bool` and `ExitCode *int` to `tmux.CaptureResult` and extend `queryPaneMetadata` in `internal/tmux/send.go` to read `#{pane_dead}` and `#{pane_dead_status}` in the existing `display-message` call; verify with tests covering alive panes, exit code `0`, and non-zero exit codes.
- [x] 2.2 Introduce `tmux.ErrSessionEnded` (carrying session name and optional exit code) and update `Send`, `Mouse`, `Wait`, and `Capture` so mutations fail immediately on dead panes, waits abort immediately on pane exit (returning `lastSnap` + `ErrSessionEnded`), and plain `Capture` returns the preserved final screen with `PaneDead: true` and `ExitCode`; verify with tests in `internal/tmux/`.
- [x] 2.3 Update `internal/app/service.go` and `internal/app/recording.go` to map `ErrSessionEnded` to application error code `session_ended`, add recording `session_exit` fallback lookup when a non-`--keep` session has vanished (replacing raw `no server running` / missing-session errors), and teach the flight recorder sampler to log `session_exit` when a `--keep` pane becomes dead; verify with tests in `internal/app/` and `internal/recorder/`.

## 3. CLI, MCP, and Documentation

- [x] 3.1 Add `--keep` to `taimux start`, surface exited status in `taimux ls` and `taimux capture` text/JSON outputs, and ensure `session_ended` errors render cleanly in CLI text and JSON modes; verify with CLI tests in `cmd/taimux/`.
- [x] 3.2 Expose `keep` on MCP `taimux_start`, include `pane_dead` and `exit_code` in `taimux_list` / `taimux_capture` responses, and propagate `session_ended` errors across MCP tools; verify with MCP tests in `internal/mcp/`.
- [x] 3.3 Document `--keep` and `session_ended` behavior in `README.md` and run `go test ./...` to confirm the full test suite passes.
