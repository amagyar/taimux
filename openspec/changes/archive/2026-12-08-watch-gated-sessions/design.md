# Design

## Context

See `proposal.md` for motivation (`REVIEW.md` findings `F5`, `F6`, and §3 UX gaps). Currently:
- Native watch mode (`internal/tmux/watch.go`) does not set `set-clipboard off` or `allow-passthrough off`, and uses `detach-client -E` with a shell snippet that exits `1` on kill failure without re-attaching.
- Contained watch mode (`internal/tmux/contained_attach.go:243`) copies raw PTY output to `stdout` via `io.Copy(stdout, ptm)`.
- `hasReadOnlyWatchers` (`internal/tmux/watch.go:245`) is dead code outside tests, and neither `SessionInfo` nor `CaptureResult` exposes a watcher count.

## Goals / Non-Goals

**Goals:**
- Prevent OSC 52 clipboard overwrites and OSC 8 hyperlinks from reaching human watchers in both native and contained watch modes.
- Keep the human watcher attached on native emergency-kill failure (matching contained watch mode).
- Gate `exec`, `send`, and `job_submit` on active read-only watcher presence when `--require-watcher` or `mcp.require_watcher` is set, and expose `watchers` count in `ls` and `capture`.

**Non-Goals:**
- Replacing tmux as the terminal emulator or sanitizing arbitrary benign SGR/cursor CSI sequences.
- Automatic idle-unwatched kill timers (can be added later on top of `WatcherCount` if needed).

## Decisions

1. **Escape-sequence hardening in both watch paths (`F5`)**
   - *Native path (`internal/tmux/watch.go`):* Set `set-option -s set-clipboard off` and `set-option -t <watchID> allow-passthrough off` (best-effort for tmux versions where `allow-passthrough` or `allow-set-clipboard` is supported; verify against tmux >= 3.2).
   - *Contained path (`internal/tmux/contained_attach.go`):* Wrap `stdout` in a small streaming `oscSanitizingWriter` that strips `ESC ] 52 ; ... (BEL | ST)` and `ESC ] 8 ; ... (BEL | ST)` sequences across chunk boundaries while passing all other bytes through without buffering delay.
   - *Rationale:* Native tmux handles OSC filtering via server/window options; contained mode already has a host-owned output proxy where a streaming state machine cleanly strips OSC 52/8.

2. **Native kill-failure re-attach**
   - Update `killCmd` in `internal/tmux/watch.go:121`: when `__watch-kill` exits non-zero, print the error to stderr and `exec` `helper --socket <socket> --tmux-bin <bin> attach -w <name>` (if the session still exists) so the watcher is not dropped out while the session keeps running.
   - *Alternative considered:* Using `run-shell` instead of `detach-client -E`. Rejected because `run-shell` executes inside the confined tmux server trust domain for protected sessions, whereas `detach-client -E` executes on the host client.

3. **Watcher counting and `RequireWatcher` gating (`F6`)**
   - Replace dead `hasReadOnlyWatchers` with `WatcherCount(ctx, name) (int, error)` on `tmux.Client`:
     - Native sessions: count read-only non-control clients (`client_readonly == "1" && client_control_mode == "0"`) attached to either the session or its grouped watch session (`@taimux_watch_session`).
     - Contained sessions: track active host watch proxies via a per-watcher lockfile/PID entry in the host session runtime dir (`watchers/<pid>.lock` with `flock` so crashed watchers are automatically cleaned up).
   - Persist `RequireWatcher bool` on `sessionRecord` (`internal/tmux/registry.go`) and expose `Watchers int` on `SessionInfo` and `CaptureResult`.
   - Enforce the gate in `internal/app` (`Exec`, `Send`, `Submit`): when `record.RequireWatcher` is true and `WatcherCount == 0`, return `&app.Error{Code: "no_watcher", ...}` before mutating the pane.

## Risks / Trade-offs

- [Risk] Older tmux versions (e.g., 3.2) do not support `allow-passthrough` (added in 3.3) → Mitigation: apply `set-clipboard off` unconditionally (supported since tmux 1.5) and apply `allow-passthrough off` / `allow-set-clipboard off` when supported by the detected tmux version, without failing attach on 3.2.
- [Risk] Re-execing `attach -w` on kill failure if the session actually died right after `__watch-kill` returned an error → Mitigation: `attach -w` exits cleanly with session-not-found rather than looping.
