# Proposal

## Why

Field testing `taimux` against a real TUI application surfaced several agent-ergonomics rough edges:
1. After a recorded session exits (or when `--run <id>` is passed), `taimux log` and `taimux replay` only look under `<caller-cwd>/.taimux/recordings`, failing with a raw `lstat` error whenever the caller is in a different working directory than where the session started.
2. There is no `resize` command or MCP tool to test responsive TUI layouts after session start, even though `taimux` already manages `window-size manual`.
3. `taimux job submit` emits an `"exec requires an idle sh/bash/zsh shell..."` error when a TUI is in the foreground, `send` log summaries omit `--enter` and wait flags, and `send --help` does not document the accepted tmux key-name grammar.

## What Changes

- Add cross-directory post-exit recording lookup:
  - Record an index entry (`namespace`, `session`, `run_id`, `run_dir`, `created_at`) in owner-verified user state whenever a recorded session starts, so `taimux log` and `taimux replay` (including `--run <id>`) resolve recordings regardless of the caller's working directory when `--record-dir` is not overridden.
  - Replace raw `lstat` error leaks on missing recordings with an actionable message hinting `--record` / `--record-dir`.
  - Include `--enter` and wait flags (`--settle`, `--wait-for`, `--wait-for-new`) in recorded `send` event summaries.
- Add dynamic viewport resize across CLI and MCP:
  - Add `taimux resize <name> --cols <W> --rows <H>` (validating positive bounds, applying `resize-window` while keeping `window-size manual`, and recording a `"resize"` event when recording is enabled).
  - Expose equivalent `taimux_resize` MCP tool in `taimux mcp`.
- Polish CLI/MCP error copy and help text:
  - Make shell-idle validation errors command-neutral (not saying `"exec requires..."` for `job submit`) and clarify when the pane is busy with a foreground program vs. running an unsupported shell.
  - Document accepted tmux named-key grammar (`Enter`, `Escape`, `Tab`, `C-c`, `Up`, `Down`, `Left`, `Right`, `M-x`, etc.) in `taimux send --help`, and clarify in `README.md` that `exec` runs inside the session pane while capturing structured output independently of scrollback.

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-management`: Modify "Manual viewport geometry lock" to support explicit dynamic resizing via `taimux resize <name> --cols <W> --rows <H>` while keeping `window-size manual` locked against attaching clients.
- `mcp-server`: Modify "Stdio MCP server exposing terminal tools" to register and expose `taimux_resize`.
- `session-recording`: Modify "Recording lookup preserves run ownership" so `log` and `replay` resolve recorded runs across working directories after session exit and report clear actionable errors when no recording exists, and record `send` flags and `resize` events in the timeline.

## Impact

- `internal/recorder/` & `internal/app/recording.go` & `cmd/taimux/main.go`: User-state recording run index, cross-cwd lookup fallback in `resolveRecordingSessionDir`, clearer missing-recording error, enriched `formatSendSummary`, and `"resize"` event recording.
- `internal/tmux/`, `internal/app/`, `cmd/taimux/main.go`, `internal/mcp/`: `Resize` service method, `taimux resize` CLI subcommand, and `taimux_resize` MCP tool.
- `internal/app/jobs.go`: Command-neutral busy-shell error copy.
- `cmd/taimux/main.go` & `README.md`: `send --help` key grammar examples and `exec` pane-echo clarification.
