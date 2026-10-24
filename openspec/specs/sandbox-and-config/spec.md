# sandbox-and-config Specification

## Purpose

Loads global and project-scoped configuration files (`.taimux.yaml` and `~/.config/taimux/config.yaml`) and enforces pluggable process sandboxing (`seatbelt` on macOS, `bwrap` on Linux, `docker`, or custom command wrappers) on spawned terminal sessions.

## Requirements

### Requirement: Hierarchical configuration loading
The system SHALL load configuration defaults from `~/.config/taimux/config.yaml` (or `$XDG_CONFIG_HOME/taimux/config.yaml`), merge project-level overrides from `.taimux.yaml` in the current working directory (or nearest parent), and allow CLI flags to override both.

#### Scenario: Project configuration overrides global viewport and screenshot defaults
- **WHEN** `~/.config/taimux/config.yaml` sets `viewport.cols: 80` and `./.taimux.yaml` sets `viewport.cols: 140`
- **THEN** running `taimux start app` without `--cols` creates a session with 140 columns

### Requirement: Automatic policy-driven session sandboxing
The system SHALL wrap newly spawned session shell or command processes in the configured sandbox driver (`auto`, `seatbelt`, `bwrap`, `docker`, `custom`, or `none`) restricting filesystem writes to configured `writable_paths` (defaulting to current workspace and `/tmp`) and enforcing `allow_network` policy.

#### Scenario: Auto sandbox driver selects OS-appropriate backend
- **WHEN** `sandbox.enabled: true` and `sandbox.driver: auto` are configured
- **THEN** `taimux start` wraps the pane shell using `sandbox-exec` (Seatbelt profile) on macOS and `bwrap` (Bubblewrap) on Linux

#### Scenario: Sandbox blocks unauthorized filesystem writes outside workspace
- **WHEN** a session is started with sandboxing enabled and `writable_paths: [".", "/tmp"]`
- **THEN** an agent running `taimux exec dev "touch ~/unauthorized_file"` fails with a permission denied error while writes inside the current project directory succeed

### Requirement: Flight recorder configuration settings
The system SHALL support a `recording` configuration block (`enabled`, `output_dir`, `interval_ms`) in `~/.config/taimux/config.yaml` and `.taimux.yaml`, defaulting to `enabled: false`, `output_dir: ".taimux/recordings"`, and `interval_ms: 100`, with CLI flag overrides (`--record`, `--record-dir`).

#### Scenario: Enabling session recording via project configuration
- **WHEN** `.taimux.yaml` sets `recording.enabled: true` and `recording.interval_ms: 100`
- **THEN** running `taimux start app` automatically initializes flight recording in the configured `output_dir` without requiring `--record` on the command line
