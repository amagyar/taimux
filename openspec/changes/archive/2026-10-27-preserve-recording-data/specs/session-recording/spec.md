# Spec Delta

## ADDED Requirements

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
Active recording writes SHALL use the recording directory assigned to that session. Historical log and replay requests SHALL select the latest initialized recording for the requested name in the configured root, with read-only lookup of legacy recordings for safe single-component names. Unrecorded sessions SHALL NOT append to historical recordings.

#### Scenario: Log and replay after a recorded restart
- **WHEN** two completed recordings have the same session name and log or replay is requested after the session exits
- **THEN** the latest recording is selected and both recordings remain on disk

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
