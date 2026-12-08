# Spec Delta

## MODIFIED Requirements

### Requirement: Human watch mode with emergency kill switch
The system SHALL support interactive and read-only watch attach with a protection-badged HUD (`SANDBOXED`, `UNRESTRICTED`, or `LEGACY`), Ctrl+K emergency termination, and OSC 52/8 escape-sequence blocking. Emergency termination SHALL stop the exact session and tracked processes within its cleanup scope and detach on success; if native termination fails, the watcher SHALL report the error and re-attach. Interactive clients SHALL retain normal Ctrl+K behavior.

#### Scenario: Watch mode blocks accidental typing
- **WHEN** a human attaches via `taimux attach -w app` and types alphanumeric keys or Enter
- **THEN** the keystrokes are not forwarded to the terminal pane running inside `app`

#### Scenario: Watch HUD displays session protection level
- **WHEN** a human attaches via `taimux attach -w app` in either native or full-containment mode
- **THEN** the watch status HUD visibly displays `SANDBOXED` for protected sessions, `UNRESTRICTED` for unsandboxed sessions, or `LEGACY` for legacy unverified sessions

#### Scenario: Watch mode blocks clipboard and hyperlink escape sequences
- **WHEN** an agent pane emits an OSC 52 clipboard sequence or OSC 8 hyperlink sequence while a human is attached in watch mode (native or contained)
- **THEN** the sequence is blocked or stripped before reaching the watcher's terminal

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
- **THEN** the user receives an actionable failure identifying the session rather than a successful termination message, and the native watcher re-attaches to the still-running session instead of leaving the viewer detached

## ADDED Requirements

### Requirement: Watcher-gated execution and watcher visibility
The system SHALL support `--require-watcher` on `taimux start` and `mcp.require_watcher` in configuration. When a session requires a watcher, `exec`, `send`, and `job_submit` SHALL fail with error code `no_watcher` while no read-only human watcher is attached. `ls` (`taimux_list`) and `capture` (`taimux_capture`) SHALL report the active read-only `watchers` count for each session.

#### Scenario: Unwatched execution is rejected when require-watcher is enabled
- **WHEN** a session is started with `--require-watcher` (or `mcp.require_watcher: true`) and no read-only human watcher is attached
- **THEN** invoking `exec`, `send`, or `job_submit` fails with error code `no_watcher` without sending input to the pane

#### Scenario: Execution succeeds once a human watcher attaches
- **WHEN** a read-only human watcher attaches via `taimux attach -w` to a session started with `--require-watcher`
- **THEN** `exec`, `send`, and `job_submit` succeed and `ls` and `capture` report `watchers >= 1`
