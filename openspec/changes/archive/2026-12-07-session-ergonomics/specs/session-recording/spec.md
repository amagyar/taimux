# Spec Delta

## MODIFIED Requirements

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
