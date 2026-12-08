# sandbox-and-config Specification

## Purpose

Loads global and project-scoped configuration files (`.taimux.yaml` and `~/.config/taimux/config.yaml`) and enforces pluggable process sandboxing (`seatbelt` on macOS, `bwrap` on Linux, `docker`, or custom command wrappers) on spawned terminal sessions.

## Requirements

### Requirement: Hierarchical configuration loading
The system SHALL load defaults from `~/.config/taimux/config.yaml` (or `$XDG_CONFIG_HOME/taimux/config.yaml`), merge project-level `.taimux.yaml` overrides only when the project directory is explicitly trusted via `taimux trust`, and allow CLI flags to override both. Project configuration SHALL NOT set executable paths (`tmux.binary`, `sandbox.custom_command`) and SHALL only tighten global sandbox policy. Untrusted project configs SHALL be ignored with a stderr notice.

#### Scenario: Project configuration overrides global viewport and screenshot defaults
- **WHEN** `~/.config/taimux/config.yaml` sets `viewport.cols: 80` and `./.taimux.yaml` in a directory trusted via `taimux trust` sets `viewport.cols: 140`
- **THEN** running `taimux start app` without `--cols` creates a session with 140 columns

#### Scenario: Untrusted project configuration is ignored
- **WHEN** a user runs `taimux ls` or `taimux start app` inside a directory containing `.taimux.yaml` that has not been trusted
- **THEN** the project config is ignored, global config remains in effect, and a notice is printed to stderr explaining how to trust the directory

#### Scenario: Executable keys in project configuration are rejected
- **WHEN** a trusted or untrusted `.taimux.yaml` specifies `tmux.binary` or `sandbox.custom_command`
- **THEN** the system never executes those values from project config and fails closed or reports a policy error without invoking the configured path

#### Scenario: Project configuration cannot weaken global sandbox policy
- **WHEN** global config enables `sandbox.enabled: true`, sets `sandbox.allow_network: false`, or sets `sandbox.containment: full`, and a trusted `.taimux.yaml` attempts to disable sandboxing, enable network access, downgrade containment to `native`, or add `writable_paths` outside the global writable set
- **THEN** configuration loading fails with a policy violation error rather than weakening the effective sandbox policy

### Requirement: Automatic policy-driven session sandboxing
The system SHALL enforce the configured session filesystem and network policy on pane processes and all processes launched through tmux server commands. A session SHALL NOT gain less restricted execution through a tmux control endpoint. Enabled sandboxing SHALL fail closed if the selected driver cannot enforce this boundary.

#### Scenario: Auto sandbox driver selects OS-appropriate backend
- **WHEN** `sandbox.enabled: true` and `sandbox.driver: auto` are configured
- **THEN** session startup selects Seatbelt on macOS or Bubblewrap on Linux and either establishes the complete policy boundary or reports an actionable unsupported-boundary error without creating an unrestricted session

#### Scenario: Native backend remains the default
- **WHEN** sandboxing is enabled with driver `auto` and no full-containment backend is explicitly selected
- **THEN** macOS uses native Seatbelt with its documented cleanup scope and does not require a container runtime or virtual machine

#### Scenario: Daemon cleanup scope does not relax sandbox policy
- **WHEN** a macOS descendant leaves tracked OS session ownership while retaining its inherited Seatbelt policy
- **THEN** the filesystem and network restrictions continue to apply even though native cleanup makes no promise to stop that separately daemonized process

#### Scenario: Sandbox blocks unauthorized filesystem writes outside workspace
- **WHEN** a sandboxed session permits writes only inside its workspace and temporary storage
- **THEN** writes inside those locations succeed and a direct write to a file outside the policy fails

#### Scenario: Server-mediated execution cannot bypass filesystem restrictions
- **WHEN** a sandboxed pane invokes tmux `run-shell`, `new-window`, or an equivalent process-launching operation to write outside its policy
- **THEN** the operation is rejected or the launched process remains confined and the unauthorized file is not created

#### Scenario: A less restricted server is not an escape route
- **WHEN** a sandboxed pane attempts to address another session's less restricted server or the user's personal tmux server using an explicit socket path
- **THEN** it cannot use that endpoint to execute outside its policy

#### Scenario: Network denial applies to server-created descendants
- **WHEN** a session with `allow_network: false` launches a command through the tmux server
- **THEN** external network connections remain denied while the local control transport needed for managed session operations remains available

#### Scenario: Unverified driver cannot silently disable protection
- **WHEN** enabled sandboxing selects a missing driver, `none`, an empty driver value, or a custom wrapper that does not meet the required boundary
- **THEN** startup fails with a specific error and does not fall back to unrestricted execution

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
