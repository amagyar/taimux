# session-recording Specification

## Purpose

Records an opt-in, time-accurate flight log (`events.jsonl`) and differential PNG frame timeline for `taimux` terminal sessions, and provides CLI timeline inspection (`taimux log`) and standalone HTML playback (`taimux replay`).

## Requirements

### Requirement: Opt-in differential session recording with millisecond timestamps
The system SHALL support starting a session with `--record` (or `recording.enabled: true` in configuration) to record structured action events (`start`, `exec`, `send`, `click`, `scroll`, `capture`) and differential viewport PNG frames sampled whenever the rendered screen digest changes, storing each entry with its monotonic `elapsed_ms` offset in `events.jsonl`.

#### Scenario: Multi-second command captures intermediate visual frames with real timing
- **WHEN** a session is started with `taimux start dev --record` and runs a 2-second command that updates the terminal output multiple times
- **THEN** the flight recorder writes only the changed intermediate PNG frames and action events to the session's recording directory with monotonically increasing `elapsed_ms` timestamps reflecting when each screen update occurred

#### Scenario: Idle terminal periods do not write duplicate frames
- **WHEN** a recorded session's terminal viewport and cursor position remain unchanged across multiple sampler ticks
- **THEN** the flight recorder skips writing redundant PNG frames until the viewport digest changes again

### Requirement: Session timeline inspection via `taimux log`
The system SHALL provide a `taimux log <name>` command that reads the most recent recording for `<name>` and outputs the chronological timeline of recorded actions, durations, exit codes, and frame paths in plain text or JSON (`--format json`).

#### Scenario: Inspecting recorded session steps as JSON
- **WHEN** a user or agent runs `taimux log dev --format json` after executing commands in a recorded session
- **THEN** the system outputs a JSON array of recorded timeline entries including `seq`, `elapsed_ms`, `type`, `summary`, `exit_code`, and `frame_path`

### Requirement: Standalone time-accurate HTML player generation via `taimux replay`
The system SHALL provide a `taimux replay <name> --html <path>` command that generates a self-contained HTML file embedding the recorded `events.jsonl` timeline and base64 PNG frames, scheduling playback using the real `elapsed_ms` deltas between frames with `1x`/`2x`/`4x` speed controls and an idle-pause cap toggle.

#### Scenario: Exporting a standalone HTML replay
- **WHEN** a user runs `taimux replay dev --html /tmp/dev-replay.html`
- **THEN** the system writes a self-contained HTML file at `/tmp/dev-replay.html` containing the embedded frame data, action timeline sidebar, playback scrubber, and real-time `elapsed_ms` delta scheduler
