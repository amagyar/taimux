# Spec Delta

## MODIFIED Requirements

### Requirement: Flight recorder configuration settings
The system SHALL support recording settings `enabled`, `output_dir`, and `interval_ms`, defaulting to false, `.taimux/recordings`, and 100 respectively, with CLI `--record` and `--record-dir` overrides. CLI and MCP SHALL use the resolved settings through the same session service. Enabled recording SHALL either initialize successfully or fail startup explicitly.

#### Scenario: Enabling session recording via project configuration
- **WHEN** `.taimux.yaml` sets `recording.enabled: true` and `recording.interval_ms: 100`
- **THEN** CLI and MCP session starts initialize recording in the configured output root without requiring a CLI flag

#### Scenario: Recording initialization fails
- **WHEN** recording is enabled but its directory, writer, or sampler cannot be initialized
- **THEN** startup reports the recording failure and cleans up the newly created session and partial run instead of reporting an unrecorded successful start

#### Scenario: Disabled recording does not reuse old recordings
- **WHEN** a new unrecorded session reuses the name of a previously recorded session
- **THEN** subsequent actions do not append to the old run merely because files for that name already exist
