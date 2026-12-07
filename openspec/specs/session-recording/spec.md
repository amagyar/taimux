# session-recording Specification

## Purpose

Records an opt-in, time-accurate flight log (`events.jsonl`) and differential PNG frame timeline for `taimux` terminal sessions, and provides CLI timeline inspection (`taimux log`) and standalone HTML playback (`taimux replay`).

## Requirements

### Requirement: Opt-in differential session recording with millisecond timestamps
The system SHALL honor `--record` or `recording.enabled: true` for CLI and MCP session starts and record action events and changed viewport frames with monotonic `elapsed_ms`. Concurrent producers SHALL produce one ordered timeline per recording run without duplicate sequence numbers, replaced frames, or actions duplicated by transport adapters.

#### Scenario: Multi-second command captures intermediate visual frames with real timing
- **WHEN** a recorded session runs a two-second command that updates the screen several times
- **THEN** changed intermediate PNG frames and action events retain their real update timing and monotonically increasing sequence numbers

#### Scenario: Idle terminal periods do not write duplicate frames
- **WHEN** the recorded viewport and cursor state remain unchanged across sampler ticks
- **THEN** redundant frame events and PNG files are skipped until the viewport digest changes

#### Scenario: CLI and MCP produce equivalent action timelines
- **WHEN** equivalent start, exec, send, mouse, wait, capture, and kill operations are performed through either interface
- **THEN** each accepted action is recorded once with transport-independent semantics, including job identity where applicable

#### Scenario: Multiple producers commit concurrently
- **WHEN** a sampler and independent CLI/MCP processes submit 32 events concurrently
- **THEN** all accepted events have unique increasing sequence numbers, nondecreasing elapsed offsets, and references to immutable committed frame files

### Requirement: Session timeline inspection via `taimux log`
The system SHALL provide `taimux log <name>` in text and JSON formats, resolving the latest recording run for that session name in the selected namespace. An explicit `--run <id>` SHALL select a retained earlier run. Entries SHALL include sequence, elapsed time, type, summary, optional duration/exit code, and frame path.

#### Scenario: Inspecting recorded session steps as JSON
- **WHEN** an agent runs `taimux log dev --format json`
- **THEN** it receives the latest run's chronological entries including `seq`, `elapsed_ms`, `type`, `summary`, `exit_code` when present, and `frame_path` when present

#### Scenario: Read a previous session incarnation
- **WHEN** two recording runs exist for `dev` and a caller supplies the first run's ID
- **THEN** log returns that run without changing or deleting either run

### Requirement: Standalone time-accurate HTML player generation via `taimux replay`
The system SHALL export a self-contained replay with embedded frames, timeline, scrubber, real `elapsed_ms` scheduling, speed controls, and idle capping. All session names, summaries, and event text SHALL remain inert data in HTML and JavaScript. Replay SHALL support latest-run and explicit-run selection without fetching external assets.

#### Scenario: Exporting a standalone HTML replay
- **WHEN** a user runs `taimux replay dev --html /tmp/dev-replay.html`
- **THEN** the generated standalone player embeds the selected run, timeline, frames, playback scrubber, and delta scheduler with 1x/2x/4x and idle-cap controls

#### Scenario: Script terminators remain data
- **WHEN** a recording summary contains `</script>`, quotes, ampersands, or JavaScript-looking text
- **THEN** the replay loads successfully, displays the original text, and executes none of that recorded content

#### Scenario: HTML markup remains text
- **WHEN** a session name or action summary contains HTML tags or event-handler attributes
- **THEN** it is displayed as text without creating corresponding DOM elements or firing event handlers

### Requirement: Non-destructive recording allocation
The system SHALL allocate a distinct recording directory for each recorded session start without deleting or overwriting existing recordings or unrelated files. Session names SHALL be stored as metadata rather than used to construct new recording paths. Initialization errors SHALL preserve pre-existing data.

#### Scenario: Path-like session names preserve existing data
- **WHEN** a recorded session is started with a name such as `/` or a name containing a path separator
- **THEN** existing files in and beside the recording root remain unchanged and the recording uses an opaque run directory

#### Scenario: Reusing a session name preserves history
- **WHEN** a new recorded session reuses a previous session name
- **THEN** the new recording has a distinct directory and the previous recording remains intact

#### Scenario: Unsafe managed directory fails without overwriting data
- **WHEN** the managed run directory is replaced by a symlink or non-directory
- **THEN** recording initialization fails without changing the existing target data

### Requirement: Recording lookup preserves run ownership
Active recording writes SHALL use the recording directory assigned to that session. Historical `log` and `replay` requests SHALL resolve the latest recording for the requested name (or explicit `--run <id>`) in the selected namespace across working directories via user-state metadata when `--record-dir` is not set, with read-only legacy fallback. Missing recordings SHALL report an actionable hint instead of a raw `lstat` error. Unrecorded sessions SHALL NOT append to historical recordings.

#### Scenario: Log and replay after a recorded restart
- **WHEN** two completed recordings have the same session name and log or replay is requested after the session exits
- **THEN** the latest recording is selected and both recordings remain on disk

#### Scenario: Log and replay from a different working directory after session exit
- **WHEN** a recorded session was started in `/repo-a`, later exited, and a caller invokes `taimux log <name>` or `taimux replay <name>` (with or without `--run <id>`) from `/tmp` without `--record-dir`
- **THEN** the system resolves the recording run from user-state metadata without requiring the caller to match the session's original working directory

#### Scenario: Missing recording reports an actionable hint
- **WHEN** `taimux log` or `taimux replay` is invoked for a session with no recording
- **THEN** the error states that no recording was found and hints that the session may not have been started with `--record` (or to pass `--record-dir`), without leaking a raw `lstat` error

#### Scenario: Legacy recording compatibility
- **WHEN** a legacy recording exists under a safe single-component session name and no newer recording exists
- **THEN** log and replay can read that recording without migrating or modifying it

#### Scenario: Default replay export preserves the source recording
- **WHEN** replay is requested without an explicit HTML output path for a legacy or new recording
- **THEN** the system creates and reports a unique export outside the recording directory without modifying the recording or overwriting existing exports

#### Scenario: Temporary export directory overlaps the recording
- **WHEN** default replay export would use a temporary directory inside the source recording
- **THEN** the system rejects the export without modifying the recording and directs the caller to select an external HTML output path

#### Scenario: Unrecorded name reuse
- **WHEN** an unrecorded session reuses the name of a historical recording and receives an action
- **THEN** the historical recording remains unchanged

### Requirement: Recording root containment and preservation
New runs SHALL use opaque filesystem IDs under the selected recording root. Session display names SHALL NOT determine destructive filesystem paths. Startup SHALL preserve all existing runs and reject any path or symlink redirection escaping the root. Data for separate namespaces and session incarnations SHALL remain distinct.

#### Scenario: Slash session cannot erase sibling recordings
- **WHEN** a recording is requested for a session named `/`
- **THEN** startup either safely allocates an opaque run directory or rejects the name before recording writes, and the root and all sibling recordings remain untouched

#### Scenario: Recording path is redirected through a symlink
- **WHEN** a run directory, index, or frame destination would resolve outside the verified recording root
- **THEN** the operation fails without modifying the external target

#### Scenario: Legacy recording remains readable
- **WHEN** only a pre-upgrade `<output_dir>/<session>` recording exists
- **THEN** log and replay can read it through a validated read-only compatibility path without rewriting or deleting it

### Requirement: Recoverable event and frame publication
An acknowledged recording event SHALL reference an existing fully published frame if a frame is present. After an interrupted commit, the next writer SHALL recover the valid committed timeline before assigning another sequence number. Corrupt interior events SHALL be reported rather than silently skipped. A background sampler SHALL detach from the invoking `start` process group to keep capturing changes, and stopping or rolling back a recorded session SHALL stop and join it before returning.

#### Scenario: Writer exits during commit
- **WHEN** a recording writer exits after frame creation or during the final event append
- **THEN** reopening preserves prior committed entries, discards or quarantines an incomplete tail, and cannot reuse an already committed event's frame path

#### Scenario: Background sampler survives start exit
- **WHEN** `taimux start --record` exits in a caller that reaps its process group and the session screen subsequently changes without another `taimux` command
- **THEN** the detached background sampler remains alive and records the updated viewport frame automatically

#### Scenario: Session termination joins background sampler
- **WHEN** a recorded session is terminated via `kill`, `kill --all`, or emergency watch termination
- **THEN** the background sampler stops and completes any in-flight commit before termination returns, and no further files or events are written to the run directory afterward

#### Scenario: Startup rollback stops any started sampler
- **WHEN** recorded session startup fails after initializing or starting the recording sampler
- **THEN** startup rollback stops and joins the sampler before removing the partial run directory so cleanup succeeds without leaving stray files
