# Design

## Context

See [proposal.md](proposal.md) for motivation and scope, and [specs/session-monitoring/spec.md](specs/session-monitoring/spec.md) for the behavioral contract.

`taimux` is a Unix-only (macOS/Linux) Go CLI with a deliberately minimal dependency footprint (`go.mod` currently has 5 direct dependencies and no TUI or web frameworks). The codebase already provides the core host-side primitives needed for live oversight:
- Namespace registries under `/tmp/taimux-state-<uid>/<hash>/registry.json` (`internal/tmux/registry.go`), each storing its logical namespace name and immutable session identity (`ID`, `TmuxID`, protection/containment mode, `RequireWatcher`, cleanup scope).
- Non-mutating session listing, `capture-pane -e -p` screen capture, durable job listing, and lifecycle events (`internal/app/service.go`, `internal/app/events.go`).
- ANSI SGR parsing into a 2D cell grid with Unicode display-width handling (`internal/render/ansi.go`, `internal/render/unicode.go`).
- Flight recording event logs (`internal/recorder/recorder.go`) and host-owned read-only watch/interactive attach + emergency kill (`internal/tmux/watch.go`, `internal/app/termination.go`).

## Goals / Non-Goals

**Goals:**
- Deliver a responsive, host-owned Terminal TUI (`taimux top`, alias `monitor`) with zero new third-party dependencies in `go.mod`.
- Cleanly separate the **read-only observation/aggregation layer** (`internal/monitor`) from the **TTY rendering/input loop** so a future local web dashboard can reuse the same state snapshots without duplicating tmux/job/recording polling logic.
- Safely render live full-screen TUI sessions (such as `opencode`) via parsed 2D ANSI cells without resizing locked session viewports or leaking untrusted escape sequences to the host terminal.
- Support both keyboard and SGR mouse interaction, seamless terminal handoff to `taimux attach -w` / `taimux attach` with return on detach, and immutable-ID `Ctrl+K` emergency termination.

**Non-Goals:**
- Local web dashboard / HTTP server (deferred to a future change; enabled by the decoupled observation layer).
- Multi-pane tmux watch grid orchestration.
- Counting passive monitor polling as an active `--require-watcher` client.
- Running any agent-side or container-side helper binaries inside confined sessions.

## Decisions

### 1. Zero-New-Dependencies Raw-TTY TUI with SGR Mouse Support
- **Decision:** Build the TUI in a dedicated `internal/monitor` (or `internal/tui`) package using Go stdlib + existing `golang.org/x/sys/unix` (termios raw mode, `TIOCGWINSZ`, `SIGWINCH`) + existing `internal/render` (ANSI cell parsing and Unicode cell widths), with SGR mouse mode (`\x1b[?1000h\x1b[?1006h`) enabled.
- **Rationale:** `taimux` is Unix-only and actively hardens its supply chain (`go.mod` has only 5 direct deps). Raw-TTY alternate-screen rendering with a double-buffered cell grid + diff writer is ~500-700 lines, gives exact control over terminal teardown/restore during `tmux attach` handoff, and makes input/mouse/layout behavior directly unit-testable without framework mocks.
- **Alternatives considered:**
  - `charmbracelet/bubbletea` + `lipgloss`: Rich widget ecosystem, but adds 15-30+ transitive dependencies and still requires custom safe cell-grid rendering for the ANSI terminal preview.
  - `gdamore/tcell`: Lighter than Bubble Tea, but still adds external dependencies for features (Windows/terminfo DB) that `taimux` does not need.

### 2. Decoupled Read-Only Observation Layer (`internal/monitor`)
- **Decision:** Split the implementation into two clean layers:
  1. **Collector / Store (`internal/monitor/collector.go`)**: Discovers namespaces (all owner-verified directories in `/tmp/taimux-state-<uid>/` by default, or the single `--socket` when explicitly passed), polls session metadata, active durable jobs, selected-session ANSI capture, and best-available events into an immutable `BoardSnapshot`.
  2. **TUI Runtime (`internal/monitor/tui.go`, `screen.go`, `input.go`, `layout.go`)**: Renders `BoardSnapshot` to the alternate screen, handles keyboard/SGR mouse events, manages local UI state (selection by `(namespace, sessionID)`, zoom, pan offset, events drawer toggle, kill confirmation modal), and suspends/resumes around `attach`.
- **Rationale:** Keeps polling off the UI render goroutine, prevents slow/contained sessions from stalling keyboard input, and creates a clean transport-neutral API a future local web board can consume directly.

### 3. Safe ANSI Cell-Grid Preview Rendering
- **Decision:** Capture the selected session's visible viewport using `capture-pane -e -p` (read-only, no viewport resize), parse it through `internal/render`'s ANSI parser into a 2D cell grid, crop/pan to the preview pane bounds, and re-emit only sanitized SGR attributes (foreground/background/bold/dim/italic/underline/reverse) plus safe printable runes.
- **Rationale:** Full-screen TUIs (`opencode`, `vim`, `htop`) render cleanly with accurate colors and wide-character alignment, while untrusted OSC 52/8, window-title, DCS, and raw cursor sequences are neutralized by construction.
- **Alternatives considered:**
  - Passing raw `capture-pane -e` bytes directly to stdout: Unsafe (escape-sequence injection into host terminal) and breaks clipping/wide-character boundaries.
  - Plain-text capture (`capture-pane -p` without `-e`): Loses color/UI clarity for TUI tools like `opencode`.

### 4. All-Namespaces Discovery by Default with Explicit `--socket` Filter
- **Decision:** Add a read-only `DiscoverNamespaces()` helper in `internal/tmux` that scans the owner-verified state root (`/tmp/taimux-state-<uid>/`), validates each subdirectory's ownership/permissions (`0700`, non-symlink, same UID), skips non-registry dirs (e.g. `snapshots`), and reads `registry.json` to extract active namespace names. When `cmd.Flags().Changed("socket")` is false (and no explicit `--socket` override is passed), `taimux top` monitors all discovered namespaces (plus the configured default namespace if present); when `--socket` is explicitly set, it scopes to that namespace.
- **Rationale:** Matches the human oversight goal ("run `taimux top` to see everything happening on `taimux`") while preserving explicit namespace scoping when desired.

### 5. Immutable-ID Emergency Kill and Clean Attach Handoff
- **Decision:**
  - `Ctrl+K` captures the selected session's `(namespace, sessionID, sessionName, badge)` at prompt-open time. On confirmation (`y`/`Enter`), it invokes host-owned termination verified against `sessionID` (rejecting kill if the registry entry for `sessionName` now has a different `ID`).
  - `Enter` / `w` (or double-click) and `a` disable SGR mouse + leave alternate screen + restore original termios, execute `client.Attach(...)` synchronously on the same TTY, and on return unconditionally re-enter raw mode + alternate screen + SGR mouse and trigger an immediate refresh.
- **Rationale:** Guarantees terminal sanity even if `attach` errors or exits via `Ctrl+K`, and eliminates TOCTOU recycled-name kill races.

### 6. Polling Strategy & Contention Avoidance
- **Decision:** Run background polling on two cadences (configurable via `--interval`, default `500ms`):
  - **Session & job list refresh** across namespaces (bounded per-namespace timeout so a hung container runtime cannot freeze the board).
  - **Selected-session detail refresh** (viewport capture + events drawer only when `[e]` is expanded), avoiding capturing previews for unselected sessions.
- **Rationale:** Keeps CPU and tmux/container IPC overhead minimal even with 10+ active sessions, and avoids contending with agent `exec`/`send` operations.

## Risks / Trade-offs

- **Terminal cleanup on crash or signal (`SIGINT`/`SIGTERM`/`panic`)** → Install a deferred `Restore()` and signal handler that always disables SGR mouse (`\x1b[?1006l\x1b[?1000l`), exits alternate screen (`\x1b[?1049l`), shows cursor (`\x1b[?25h`), and restores saved `termios` before exiting.
- **Slow or unreachable container engine for a `FULL` session** → Poll each namespace/session with a short context timeout and surface per-session/per-namespace errors inline in the UI rather than blocking the render loop or hiding healthy sessions.
- **SGR mouse sequences vary slightly across older terminals** → Enable both standard button-event (`1000`) and SGR extended (`1006`) modes, silently ignore unrecognized CSI/mouse sequences, and keep every action 100% reachable via keyboard shortcuts.
- **Preview clipping on narrow terminals** → Display an explicit `WxH of COLS×ROWS` indicator in the preview header and provide `[z]` zoom (hides sidebar and events drawer) plus directional pan keys (`H/J/K/L` or focused arrows/wheel).

## Migration Plan

No data migration or breaking CLI changes. `taimux top` (alias `monitor`) is purely additive; existing `ls`, `attach`, `kill`, `log`, `replay`, and MCP interfaces remain unchanged.
