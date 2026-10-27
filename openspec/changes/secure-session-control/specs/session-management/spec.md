# Spec Delta

## MODIFIED Requirements

### Requirement: Isolated tmux server socket
The system SHALL manage agent sessions in a dedicated logical namespace (`taimux` by default, configurable with `--socket`) isolated from personal tmux. Sandboxed sessions SHALL use policy-isolated server endpoints while remaining addressable by name through namespace-level CLI and MCP lifecycle operations.

#### Scenario: Starting a session does not affect personal tmux
- **WHEN** a user or agent starts a taimux session while a personal default tmux server is running
- **THEN** the session uses taimux-controlled configuration and namespace-level operations neither list nor alter personal tmux sessions

#### Scenario: Mixed policies retain a unified session list
- **WHEN** sessions with different sandbox policies and an unrestricted session exist in one taimux namespace
- **THEN** listing returns all of them and attach, capture, and kill address only the endpoint registered to the exact requested session

#### Scenario: Killing the namespace respects endpoint isolation
- **WHEN** `taimux kill --all` is invoked for a namespace
- **THEN** all sessions and tracked processes within each backend's cleanup scope in that namespace terminate without affecting another namespace or personal tmux

#### Scenario: Legacy sessions are not upgraded by assertion
- **WHEN** a session created with the old pane-only sandbox is discovered after upgrade
- **THEN** diagnostics identify its protection as legacy and require a restart before treating it as protected by the corrected policy

### Requirement: Human watch mode with emergency kill switch
The system SHALL support interactive attach and read-only watch attach with a status HUD and Ctrl+K emergency termination. A watch client's emergency action SHALL terminate its exact session and tracked processes within the backend's cleanup scope, detach the viewer, and report the outcome. Interactive clients SHALL retain normal Ctrl+K input behavior.

#### Scenario: Watch mode blocks accidental typing
- **WHEN** a human attaches via `taimux attach -w app` and types alphanumeric keys or Enter
- **THEN** the keystrokes are not forwarded to the terminal pane running inside `app`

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

### Requirement: Session lifecycle management
The system SHALL provide commands to start (`start`), list (`ls`), and terminate (`kill`) named sessions or all active sessions (`kill --all`). Termination SHALL stop the exact session and tracked processes within its backend's documented cleanup scope. Native macOS cleanup SHALL retain ordinary reparented children in inherited OS sessions without promising universal daemon cleanup.

#### Scenario: Listing active sessions
- **WHEN** `taimux ls` (or `taimux ls --format json`) is executed with active sessions
- **THEN** the system outputs each session's name, viewport dimensions (`cols`, `rows`), foreground command, and creation timestamp

#### Scenario: Killing a specific session
- **WHEN** `taimux kill app` is executed
- **THEN** the system terminates the exact `app` session and its tracked processes within the backend's cleanup scope without terminating another session's processes

#### Scenario: Rejecting duplicate session names
- **WHEN** `taimux start app` is executed and session `app` already exists
- **THEN** the system returns a non-zero exit code with an error indicating that session `app` already exists

## ADDED Requirements

### Requirement: Native cleanup scope disclosure
The system SHALL document native cleanup scope. macOS Seatbelt cleanup SHALL cover tracked processes in inherited OS sessions, including ordinary reparented children, and SHALL NOT promise termination of descendants that create a new OS session outside tracked ownership. Linux Bubblewrap cleanup SHALL cover its isolated PID namespace. Termination success SHALL refer to the declared scope.

#### Scenario: Ordinary reparented child remains tracked
- **WHEN** a protected child starts a background process inside an inherited OS session and its intermediate parent exits
- **THEN** direct kill and watch Ctrl+K stop that tracked process and preserve another session's processes

#### Scenario: Daemon outside native macOS ownership scope
- **WHEN** a macOS descendant creates a new OS session and reparents outside tracked ownership before cleanup
- **THEN** documentation identifies that process as outside native termination guarantees, a surviving process retains its inherited sandbox restrictions, and session termination success makes no claim of universal daemon cleanup

#### Scenario: Scoped cleanup failure remains a failure
- **WHEN** a process within the declared cleanup scope cannot be stopped
- **THEN** the system reports a termination failure rather than using the documented daemon limitation to claim success
