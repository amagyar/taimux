# Spec Delta

## MODIFIED Requirements

### Requirement: Human watch mode with emergency kill switch
The system SHALL support interactive attach and read-only watch attach with a status HUD displaying the session's protection badge (`SANDBOXED`, `UNRESTRICTED`, or `LEGACY`) and Ctrl+K emergency termination. A watch client's emergency action SHALL terminate its exact session and tracked processes within the backend's cleanup scope, detach the viewer, and report the outcome. Interactive clients SHALL retain normal Ctrl+K input behavior.

#### Scenario: Watch mode blocks accidental typing
- **WHEN** a human attaches via `taimux attach -w app` and types alphanumeric keys or Enter
- **THEN** the keystrokes are not forwarded to the terminal pane running inside `app`

#### Scenario: Watch HUD displays session protection level
- **WHEN** a human attaches via `taimux attach -w app` in either native or full-containment mode
- **THEN** the watch status HUD visibly displays `SANDBOXED` for protected sessions, `UNRESTRICTED` for unsandboxed sessions, or `LEGACY` for legacy unverified sessions

#### Scenario: Emergency kill from watch mode
- **WHEN** a human attached via `taimux attach -w app` presses Ctrl+K while a command and child process are running
- **THEN** `app` and its tracked processes within the backend's cleanup scope terminate, the viewer detaches, and termination is reported instead of a literal `#{session_name}` lookup error

#### Scenario: Emergency termination targets the triggering watcher
- **WHEN** two sessions have watch clients and one viewer presses Ctrl+K
- **THEN** only that viewer's session terminates and the other session retains its watch controls

#### Scenario: Interactive editing is unaffected by watchers
- **WHEN** an interactive client presses Ctrl+K while a watch client is attached in the namespace
- **THEN** the key is forwarded as ordinary pane input and neither client is detached or its session terminated

#### Scenario: Failed termination is not reported as success
- **WHEN** the emergency action cannot terminate the target session or a tracked process within its cleanup scope
- **THEN** the user receives an actionable failure identifying the session rather than a successful termination message

### Requirement: Environment diagnostics command
The system SHALL provide a `taimux doctor` command that verifies `tmux` availability and version compatibility (`>= 3.2`), discovered fonts for screenshot rendering, available sandbox backends, loaded configuration files with project trust status, and the effective sandbox policy.

#### Scenario: Doctor reports healthy environment
- **WHEN** `taimux doctor` (or `taimux doctor --format json`) is executed on a system with `tmux >= 3.2` in `$PATH`
- **THEN** the system outputs the resolved `tmux` binary path, version, active font resolution chain, sandbox driver status, loaded global/project config paths with trust status, and effective sandbox policy with exit code 0

#### Scenario: Doctor reports missing tmux
- **WHEN** `taimux doctor` is executed and `tmux` is not found in `$PATH` or configuration
- **THEN** the system outputs an actionable error message and exits with a non-zero status code
