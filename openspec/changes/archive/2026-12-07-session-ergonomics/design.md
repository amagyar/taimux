# Design

## Context

See `proposal.md` for motivation from live TUI field testing (`olz`). Currently:
- `resolveRecordingSessionDir` (`cmd/taimux/main.go:1219-1260`) checks `ActiveRecordingDir` for live sessions, but falls back to `<caller-cwd>/.taimux/recordings` after session exit or when `--run <id>` is supplied, and prints raw `os.Lstat` errors on miss.
- `taimux` locks windows to `window-size manual` on `start`, but provides no `resize` command or MCP tool.
- `checkShell` / `checkStartupShell` (`internal/app/jobs.go:474-507`) hardcodes `"exec requires an idle sh/bash/zsh shell; use send for TUIs and REPLs"` for both `exec` and `job submit`.
- `formatSendSummary` (`internal/app/recording.go:223-231`) omits `--enter` and wait flags; `newSendCmd` (`cmd/taimux/main.go:422-425`) omits key-name examples.

## Goals / Non-Goals

**Goals:**
- Resolve post-exit recordings (`log` and `replay`, with or without `--run`) from any working directory without requiring `--record-dir`.
- Provide first-class `taimux resize` and `taimux_resize` that preserve `window-size manual` and record `"resize"` timeline events.
- Improve error clarity (`log`/`replay` missing recording, `job submit` busy shell) and `send --help` discoverability.

**Non-Goals:**
- Changing the default `recording.output_dir` (`.taimux/recordings`) for existing users.
- Breaking existing JSON error code contracts where tests or callers depend on `unsupported_shell` (keep the error code compatible or make only additive/message improvements unless explicitly decided).

## Decisions

1. **User-state recording run index (`internal/recorder/index.go` / `internal/app/recording.go`)**
   - On recorded session start (`initSessionRecording`), append/upsert an entry `{namespace, session, run_id, run_dir, created_unix_ms}` in an owner-verified JSON index under user state (e.g. `$XDG_STATE_HOME/taimux/recordings-index.json` or `~/.local/state/taimux/recordings-index.json`, atomic `0600` write, capped/pruned for stale missing paths).
   - In `resolveRecordingSessionDir`:
     - When `--record-dir` is explicitly passed, search only that root (preserving current explicit override behavior).
     - Otherwise: (1) for `--run <id>`, check `<cwd>` root first, then the user-state index; (2) for `<session>`, check `ActiveRecordingDir` (live session), then `<cwd>` root, then the latest valid entry for `(namespace, session)` in the user-state index.
   - When no recording is found, wrap `os.ErrNotExist` into a user-facing message: `no recording found for session %q (was it started with --record? Use --record-dir to specify a custom path)`.

2. **Dynamic viewport resize (`internal/tmux`, `internal/app`, `cmd/taimux`, `internal/mcp`)**
   - Add `Client.Resize(ctx, name, cols, rows)` running `resize-window -t =<name>: -x <cols> -y <rows>` (and ensuring `window-size manual` remains set) on both native and contained sessions.
   - Validate positive bounds (e.g., `cols` 1..1000, `rows` 1..500) before dispatching.
   - Route through `app.Service.Resize` so CLI (`taimux resize <name> --cols W --rows H`) and MCP (`taimux_resize`) share validation, serialization, and `"resize"` flight-recorder event emission.

3. **Command-neutral busy-shell error copy & `send` polish**
   - Update `checkShell` / `checkStartupShell` in `internal/app/jobs.go` to say `"requires an idle sh/bash/zsh shell (foreground: %q); use send for TUIs and REPLs"` while preserving error code `unsupported_shell` for backward compatibility.
   - Update `formatSendSummary` in `internal/app/recording.go` to include `--enter` and active wait flags (`--settle`, `--wait-for`, `--wait-for-new`).
   - Add a concise `Long` help section to `newSendCmd` listing common tmux key names (`Enter`, `Escape`, `Tab`, `Space`, `BSpace`, `Up`, `Down`, `Left`, `Right`, `C-c`, `C-p`, `M-x`).

## Risks / Trade-offs

- [Risk] User-state recording index grows unbounded over months of use → Mitigation: prune entries whose `run_dir` no longer exists on write, and cap retained entries (e.g. latest 500 runs).
- [Risk] Contained sessions (`full` mode) execute tmux inside a container → Mitigation: `Client.Resize` uses the existing `c.run` transport, which already routes tmux commands into the container.
