# Tasks

## 1. Cross-CWD Recording Lookup, Actionable Errors, and Richer Send Summaries

- [ ] 1.1 Add an owner-verified user-state recording index (`recordings-index.json` under `$XDG_STATE_HOME/taimux` / `~/.local/state/taimux`) updated on recorded session start (`internal/app/recording.go`), update `resolveRecordingSessionDir` (`cmd/taimux/main.go`) to consult it when `--record-dir` is not explicitly set (for both session name and `--run`), and replace raw `lstat` misses with an actionable `--record` / `--record-dir` hint; verify with CLI tests invoking `log` and `replay` from a different working directory after session exit.
- [ ] 1.2 Enrich `formatSendSummary` (`internal/app/recording.go`) to include `--enter` and active wait flags (`--settle`, `--wait-for`, `--wait-for-new`); verify with unit tests in `internal/app/`.

## 2. Dynamic Viewport Resize (CLI and MCP)

- [ ] 2.1 Implement `Client.Resize(ctx, name, cols, rows)` in `internal/tmux/` (preserving `window-size manual`, supporting both native and contained transports) and `Service.Resize` in `internal/app/` (validating bounds and recording a `"resize"` event when recording is enabled); verify with tests in `internal/tmux/` and `internal/app/`.
- [ ] 2.2 Add `taimux resize <name> --cols <W> --rows <H>` in `cmd/taimux/main.go` and `taimux_resize` in `internal/mcp/server.go` (including tool schema and validation); verify with CLI and MCP integration tests confirming updated geometry in `capture`.

## 3. Busy-Shell Error Copy, `send --help`, and Documentation

- [ ] 3.1 Update `checkShell` / `checkStartupShell` in `internal/app/jobs.go` to emit command-neutral copy identifying the foreground process (`requires an idle sh/bash/zsh shell (foreground: ...); use send for TUIs and REPLs`), add tmux named-key grammar examples to `newSendCmd` (`cmd/taimux/main.go`), and clarify `exec` pane scrollback vs. isolated output capture in `README.md`; verify with unit/CLI tests.
