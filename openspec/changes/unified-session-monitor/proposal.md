# Proposal

## Why

Today, human oversight of `taimux` sessions is limited to static snapshots (`taimux ls`) and single-session read-only attachment (`taimux attach -w <name>`). When multiple AI coding agents run concurrently across sessions, operators have no unified, live view to monitor opened terminals, check protection/containment status and active durable jobs at a glance, or rapidly jump into watch mode or trigger an emergency kill.

## What Changes

- Introduce a unified live terminal TUI monitoring board (`taimux top`, with `monitor` alias) built with zero new third-party dependencies and SGR mouse support.
- Display all active sessions across all local `taimux` namespaces by default (filtering to a single namespace when `--socket <name>` is explicitly provided), showing live status (`running` / `exited`), protection and containment badges (`FULL` / `SANDBOXED` / `UNRESTRICTED` / `LEGACY`), active durable job state, watcher counts, and a live ANSI cell preview of the selected session.
- Provide fast human oversight controls from the board: navigate/select via keyboard or mouse, zoom/pan clipped previews, inspect a collapsible best-available events drawer (recording events when enabled, falling back to controller lifecycle events), attach in read-only watch mode (`Enter` / `w` / double-click) or interactive mode (`a`) with seamless return to the board on detach, and invoke host-owned emergency termination (`Ctrl+K`) using immutable session identity.
- Preserve existing security boundaries: the monitor is strictly host-owned and read-only by default, sanitizes preview rendering through a parsed cell grid to block untrusted terminal escapes, does not satisfy `--require-watcher` while passively polling, never weakens sandbox or containment isolation, and never executes helpers inside confined sessions.

## Capabilities

### New Capabilities
- `session-monitoring`: Unified live oversight board for discovering, previewing, watching, and emergency-terminating multiple active `taimux` sessions from a single interface.

### Modified Capabilities

## Impact

- CLI command surface (`cmd/taimux`) for launching the unified monitoring board.
- Application/session observation layer (`internal/app`, `internal/tmux`, `internal/recorder`) for streaming or polling live session metadata, job status, and terminal previews without contending with agent mutations.
- Documentation (`README.md`, `docs/THREAT_MODEL.md`) describing human oversight workflows and host-only trust boundaries.
