# session-management Specification

## Purpose

Manages isolated `tmux` sessions for coding agents with deterministic manual viewport sizing, session lifecycle commands (`start`, `ls`, `kill`, `doctor`), and human interactive or read-only watch-mode attachment (`attach`, `attach -w`) with emergency termination.

## Requirements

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

### Requirement: Manual viewport geometry lock
The system SHALL create sessions with fixed terminal dimensions (`--cols` and `--rows`, defaulting to configured values such as 120x36) and set `window-size manual` so attaching human clients never resize the agent's terminal viewport. The system SHALL also provide `taimux resize <name> --cols <W> --rows <H>` to explicitly resize a session's manual viewport dimensions and deliver `SIGWINCH` to the running application while preserving `window-size manual`.

#### Scenario: Session starts with manual window size
- **WHEN** `taimux start app --cols 100 --rows 30` is executed
- **THEN** the session `app` is created at 100 columns by 30 rows with `window-size manual` enabled on the window

#### Scenario: Attaching from a larger terminal preserves agent geometry
- **WHEN** a human attaches to session `app` from a 200x60 terminal window
- **THEN** the pane dimensions inside session `app` remain 100 columns by 30 rows

#### Scenario: Explicitly resizing a session viewport
- **WHEN** `taimux resize app --cols 80 --rows 24` is executed on a running 100x30 session
- **THEN** the window and pane resize to 80x24, `window-size manual` remains enabled, and subsequent `capture` reports `cols: 80, rows: 24`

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

### Requirement: Environment diagnostics command
The system SHALL provide a `taimux doctor` command that verifies `tmux` availability and version compatibility (`>= 3.2`), discovered fonts and active font resolution chain, available sandbox backends, loaded configuration files with project trust status, and effective sandbox and MCP policies (including `require_watcher`). In `--format json` mode, fields SHALL use consistent `snake_case` keys, empty lists SHALL serialize as `[]`, and failures SHALL emit structured JSON error output.

#### Scenario: Doctor reports healthy environment
- **WHEN** `taimux doctor` (or `taimux doctor --format json`) is executed on a system with `tmux >= 3.2` in `$PATH`
- **THEN** the system outputs the resolved `tmux` binary path, version, active font resolution chain, sandbox driver status, loaded global/project config paths with trust status, and effective sandbox and MCP policies (including `require_watcher`) with exit code 0

#### Scenario: Doctor JSON uses consistent snake_case and non-null slices
- **WHEN** `taimux doctor --format json` is executed on a host with no local Nerd Fonts installed
- **THEN** `effective_sandbox` serializes all fields in `snake_case` (such as `enabled`, `containment`, `allow_network`) and `discovered_fonts` serializes as `[]` rather than `null`

#### Scenario: Doctor reports missing tmux
- **WHEN** `taimux doctor` (or `taimux doctor --format json`) is executed and `tmux` is not found in `$PATH` or configuration
- **THEN** the system outputs an actionable error message (as structured JSON in `--format json` mode) and exits with a non-zero status code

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

### Requirement: Retain exited pane on exit with --keep
The system SHALL support a `--keep` option on `taimux start` that enables tmux `remain-on-exit` for the session pane so its final screen and exit status remain inspectable after the foreground process terminates until the session is explicitly killed.

#### Scenario: Starting a session with --keep preserves the final screen after exit
- **WHEN** an agent runs `taimux start app --keep --cmd "sh -c 'echo boom; exit 7'"` and waits for the command to exit
- **THEN** the tmux session remains present with a dead pane whose final screen contains `boom` and whose exit status is `7`

#### Scenario: Killing a kept dead session cleans it up normally
- **WHEN** an agent runs `taimux kill app` on a `--keep` session whose foreground process has already exited
- **THEN** the session is terminated and removed from the namespace cleanly

#### Scenario: Listing sessions shows exited-pane status for kept sessions
- **WHEN** `taimux ls` (or `taimux ls --format json`) is executed while a `--keep` session's pane has exited with status `7`
- **THEN** the output identifies the session as exited (`pane_dead: true`, `exit_code: 7` in JSON, and an exited status indicator in text)

### Requirement: Owner-verified session bootstrap storage
Shell bootstrap files generated by taimux for managed sessions (including `ZDOTDIR` no-history shims for unrestricted and protected sessions) SHALL reside in owner-only (`0700`) directories owned by the current user, never in a shared unverified temporary path. If an existing bootstrap directory is a symlink, owned by another user, or group/world-accessible, bootstrap preparation SHALL fail closed without writing or sourcing files from that directory.

#### Scenario: Unrestricted zsh session uses owner-only bootstrap directory
- **WHEN** an unrestricted session starts with `zsh`
- **THEN** the `ZDOTDIR` shim is created inside an owner-verified `0700` directory scoped to the current user rather than a shared `/tmp/taimux-zdotdir` path

#### Scenario: Unsafe pre-existing bootstrap directory fails closed
- **WHEN** the target bootstrap directory already exists as a symlink or with group/world-accessible permissions (such as `0777` or `0755`)
- **THEN** bootstrap preparation fails closed without writing to or injecting `ZDOTDIR` from that directory

### Requirement: Watcher-gated execution and watcher visibility
The system SHALL support `--require-watcher` on `taimux start` and `mcp.require_watcher` in configuration. When a session requires a watcher, `exec`, `send`, mouse (`click`, `scroll`, `taimux_mouse`), and `job_submit` SHALL fail with error code `no_watcher` while no read-only human watcher is attached. `ls` (`taimux_list`) and `capture` (`taimux_capture`) SHALL report the active read-only `watchers` count for each session.

#### Scenario: Unwatched execution is rejected when require-watcher is enabled
- **WHEN** a session is started with `--require-watcher` (or `mcp.require_watcher: true`) and no read-only human watcher is attached
- **THEN** invoking `exec`, `send`, `click`, `scroll`, `taimux_mouse`, or `job_submit` fails with error code `no_watcher` without sending input to the pane

#### Scenario: Execution succeeds once a human watcher attaches
- **WHEN** a read-only human watcher attaches via `taimux attach -w` to a session started with `--require-watcher`
- **THEN** `exec`, `send`, `click`, `scroll`, `taimux_mouse`, and `job_submit` succeed and `ls` and `capture` report `watchers >= 1`

### Requirement: Shared viewport dimension bounds
Both `start` and `resize` SHALL enforce the same viewport dimension bounds (`1..1000` columns and `1..500` rows, with `0` on `start` selecting the configured default).

#### Scenario: Out-of-bounds viewport dimensions are rejected consistently
- **WHEN** `taimux start app --cols 1200 --rows 30` or `taimux resize app --cols 1200 --rows 30` is executed
- **THEN** both commands fail with `invalid_argument` stating the shared maximum viewport bounds

### Requirement: Output format validation and JSON error consistency
CLI commands that accept `--format` SHALL accept only `text` or `json` and SHALL fail with `invalid_argument` on unsupported values. In `--format json` mode, CLI commands SHALL emit structured JSON error payloads on failure without HTML-escaping `<`, `>`, or `&`. In text mode, `taimux exec` SHALL indicate when output exceeded the initial page and print the `job_id` for reading remaining output.

#### Scenario: Unsupported --format value is rejected
- **WHEN** a user runs `taimux ls --format yaml` or `taimux job status <id> --format jsn`
- **THEN** the command exits non-zero with an `invalid_argument` error instead of silently falling back to a default format

#### Scenario: CLI command failure emits structured JSON in --format json mode
- **WHEN** a user runs `taimux start app --format json` or `taimux click app bad 0 --format json` and the operation fails
- **THEN** stdout contains a structured JSON error payload with `error` and `message` fields and the process exits non-zero

#### Scenario: Truncated exec text output directs the user to job output
- **WHEN** `taimux exec app --cmd "..."` produces more than the initial 64 KiB page in text mode
- **THEN** the output appends a truncation marker naming the `job_id` and `next_offset` for retrieving remaining bytes
