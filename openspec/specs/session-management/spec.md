# session-management Specification

## Purpose

Manages isolated `tmux` sessions for coding agents with deterministic manual viewport sizing, session lifecycle commands (`start`, `ls`, `kill`, `doctor`), and human interactive or read-only watch-mode attachment (`attach`, `attach -w`) with emergency termination.

## Requirements

### Requirement: Isolated tmux server socket
The system SHALL manage all agent terminal sessions on a dedicated `tmux` socket (`-L taimux` by default) so agent sessions are isolated from the user's personal `tmux` server and configuration.

#### Scenario: Starting a session does not affect personal tmux
- **WHEN** a user or agent starts a `taimux` session while a personal default `tmux` server is running
- **THEN** the session is created on the isolated `taimux` socket with `taimux`-controlled options (`-f /dev/null` baseline) without listing or altering the user's default `tmux` sessions

### Requirement: Manual viewport geometry lock
The system SHALL create sessions with fixed terminal dimensions (`--cols` and `--rows`, defaulting to configured values such as 120x36) and set `window-size manual` so attaching human clients never resize the agent's terminal viewport.

#### Scenario: Session starts with manual window size
- **WHEN** `taimux start app --cols 100 --rows 30` is executed
- **THEN** the session `app` is created at 100 columns by 30 rows with `window-size manual` enabled on the window

#### Scenario: Attaching from a larger terminal preserves agent geometry
- **WHEN** a human attaches to session `app` from a 200x60 terminal window
- **THEN** the pane dimensions inside session `app` remain 100 columns by 30 rows

### Requirement: Session lifecycle management
The system SHALL provide commands to start (`start`), list (`ls`), and terminate (`kill`) named sessions or all active sessions (`kill --all`).

#### Scenario: Listing active sessions
- **WHEN** `taimux ls` (or `taimux ls --format json`) is executed with active sessions
- **THEN** the system outputs each session's name, viewport dimensions (`cols`, `rows`), foreground command, and creation timestamp

#### Scenario: Killing a specific session
- **WHEN** `taimux kill app` is executed
- **THEN** the system terminates the `app` session and its descendant processes on the `taimux` socket

#### Scenario: Rejecting duplicate session names
- **WHEN** `taimux start app` is executed and session `app` already exists
- **THEN** the system returns a non-zero exit code with an error indicating that session `app` already exists

### Requirement: Human watch mode with emergency kill switch
The system SHALL support attaching to a session interactively (`taimux attach <name>`) and in read-only watch mode (`taimux attach -w <name>`), where watch mode blocks normal input from reaching the pane, displays a status HUD, and binds an emergency hotkey to immediately terminate the session.

#### Scenario: Watch mode blocks accidental typing
- **WHEN** a human attaches via `taimux attach -w app` and types alphanumeric keys or `Enter`
- **THEN** the keystrokes are not forwarded to the terminal pane running inside `app`

#### Scenario: Emergency kill from watch mode
- **WHEN** a human attached via `taimux attach -w app` triggers the emergency kill keybinding (`Ctrl+K`)
- **THEN** the system immediately kills the `app` session, detaches the viewer, and reports that the session was terminated by the user

### Requirement: Environment diagnostics command
The system SHALL provide a `taimux doctor` command that verifies `tmux` availability and version compatibility (`>= 3.2`), discovered fonts for screenshot rendering, and available sandbox backends.

#### Scenario: Doctor reports healthy environment
- **WHEN** `taimux doctor` is executed on a system with `tmux >= 3.2` in `$PATH`
- **THEN** the system outputs the resolved `tmux` binary path, version, active font resolution chain, and sandbox driver status with exit code 0

#### Scenario: Doctor reports missing tmux
- **WHEN** `taimux doctor` is executed and `tmux` is not found in `$PATH` or configuration
- **THEN** the system outputs an actionable error message and exits with a non-zero status code
