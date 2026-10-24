# Spec Delta

## ADDED Requirements

### Requirement: Flight recorder configuration settings
The system SHALL support a `recording` configuration block (`enabled`, `output_dir`, `interval_ms`) in `~/.config/taimux/config.yaml` and `.taimux.yaml`, defaulting to `enabled: false`, `output_dir: ".taimux/recordings"`, and `interval_ms: 100`, with CLI flag overrides (`--record`, `--record-dir`).

#### Scenario: Enabling session recording via project configuration
- **WHEN** `.taimux.yaml` sets `recording.enabled: true` and `recording.interval_ms: 100`
- **THEN** running `taimux start app` automatically initializes flight recording in the configured `output_dir` without requiring `--record` on the command line
