# Proposal

## Why

Today, human oversight of `taimux` sessions is limited to static snapshots (`taimux ls`) and single-session read-only attachment (`taimux attach -w <name>`). When multiple AI coding agents run concurrently across sessions, operators have no unified, live view to monitor opened terminals, check protection/containment status and active durable jobs at a glance, or rapidly jump into watch mode or trigger an emergency kill.

## What Changes

- Introduce a unified live session monitoring board (exact form factor — terminal TUI such as `taimux board` / `taimux top`, local read-only web dashboard, or tmux watch grid — to be decided during exploration and design).
- Display all active sessions in the selected namespace (and optionally across namespaces) with live status (`running` / `exited`), protection and containment badges (`SANDBOXED` / `FULL` / `UNRESTRICTED` / `LEGACY`), active durable job state, and live terminal previews.
- Provide fast human oversight controls from the board: inspect/focus a terminal, attach in read-only watch mode (`attach -w`), view recent recording events when recording is enabled, and invoke host-owned emergency termination (`Ctrl+K` / kill) using immutable session identity.
- Preserve existing security boundaries: the monitor is strictly host-owned and read-only by default, never weakens sandbox or containment isolation, and never executes helpers inside confined sessions.

## Capabilities

### New Capabilities
- `session-monitoring`: Unified live oversight board for discovering, previewing, watching, and emergency-terminating multiple active `taimux` sessions from a single interface.

### Modified Capabilities

## Impact

- CLI command surface (`cmd/taimux`) for launching the unified monitoring board.
- Application/session observation layer (`internal/app`, `internal/tmux`, `internal/recorder`) for streaming or polling live session metadata, job status, and terminal previews without contending with agent mutations.
- Documentation (`README.md`, `docs/THREAT_MODEL.md`) describing human oversight workflows and host-only trust boundaries.
