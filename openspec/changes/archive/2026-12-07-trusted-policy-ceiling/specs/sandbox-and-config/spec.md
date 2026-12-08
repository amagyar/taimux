# Spec Delta

## MODIFIED Requirements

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
