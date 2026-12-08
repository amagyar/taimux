# Tasks

## 1. Namespace Discovery & Immutable-ID Termination Primitives

- [ ] 1.1 Add owner-verified `DiscoverNamespaces` in `internal/tmux` that scans `/tmp/taimux-state-<uid>/` (verifying `0700`, non-symlink, same-UID directories and skipping non-registry dirs like `snapshots`) and returns active logical namespace names; verify with unit tests in `internal/tmux/registry_test.go` covering multiple namespaces, unsafe/symlinked dirs, and empty state.
- [ ] 1.2 Add host-owned immutable-ID termination helper (`KillByID` / `Service.KillByID`) in `internal/tmux` and `internal/app` that verifies the target session's immutable `ID` before teardown and refuses to terminate a recycled session reusing the same name; verify with unit tests in `internal/app/service_test.go` covering matching ID teardown and recycled-name rejection.

## 2. Read-Only Observation & Aggregation Layer (`internal/monitor`)

- [ ] 2.1 Implement `BoardSnapshot` and `Collector` in `internal/monitor` to poll all discovered namespaces (or an explicit single namespace) with bounded per-namespace timeouts, aggregating session metadata, protection/containment badges (`FULL` / `SANDBOXED` / `UNRESTRICTED` / `LEGACY`), active durable job status, and watcher counts without mutating sessions or incrementing watchers; verify with unit tests in `internal/monitor/collector_test.go`.
- [ ] 2.2 Implement selected-session live ANSI viewport capture and best-available events loading (preferring recording `events.jsonl` when recording is enabled and falling back to controller `actions.jsonl`) in `internal/monitor`; verify with unit tests covering recorded sessions, unrecorded sessions, and transient session exit between ticks.

## 3. Safe ANSI Cell-Grid Preview & Zero-Dep TUI Engine (`internal/monitor`)

- [ ] 3.1 Implement the raw-TTY terminal controller (`termios` raw mode, alternate screen, `TIOCGWINSZ`, `SIGWINCH`, SGR mouse enable/disable, and guaranteed signal/panic restore) and keyboard + SGR mouse (`\x1b[<Cb;Cx;CyM/m`) input parser in `internal/monitor`; verify input and SGR mouse parsing (click, double-click, wheel, unknown CSI ignore) with unit tests in `internal/monitor/input_test.go`.
- [ ] 3.2 Implement the safe 2D ANSI preview renderer reusing `internal/render` cell parsing to crop/pan locked viewports, preserve SGR colors and wide-character widths, and strip/neutralize untrusted OSC 52/8, window-title, and cursor escapes; verify with security and rendering unit tests in `internal/monitor/preview_test.go`.
- [ ] 3.3 Implement the master-detail TUI layout and state machine (session list with badges/jobs/watchers, namespace grouping only when multiple namespaces are active, preview pane with clipping indicator + `[z]` zoom + pan, collapsible `[e]` events drawer, `Ctrl+K` confirmation modal bound to immutable session ID, and help/empty states); verify state transitions and layout rendering across terminal sizes with unit tests in `internal/monitor/tui_test.go`.

## 4. CLI Command (`taimux top`), Attach Handoff & Documentation

- [ ] 4.1 Wire `taimux top` (with `monitor` alias, `--interval` flag, all-namespaces default, and explicit `--socket` filter) in `cmd/taimux`, including non-TTY guard and clean suspend/restore handoff for read-only watch (`Enter` / `w` / double-click -> `attach -w`) and interactive attach (`a` -> `attach`) returning to the board on detach; verify with CLI tests in `cmd/taimux/monitor_test.go`.
- [ ] 4.2 Document `taimux top` workflows, keybindings, mouse controls, and host-only read-only trust boundaries (including `--require-watcher` non-satisfaction while passively polling) in `README.md` and `docs/THREAT_MODEL.md`; verify `go test ./...` passes and documented flags match `taimux top --help`.

## 5. End-to-End Integration Verification

- [ ] 5.1 Run full verification (`go test ./...`, live tmux integration tests covering multi-namespace discovery, `--require-watcher` remaining enforced while `Collector` polls, safe preview capture of a live session, and `KillByID` teardown) and confirm `go.mod` / `go.sum` gained zero new third-party dependencies.
