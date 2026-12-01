# Spec Delta

## MODIFIED Requirements

### Requirement: Synchronous shell execution with exit code and isolated output
The system SHALL provide `taimux exec <name> "<command>"` as a synchronous observer of a durable job in the session's stateful shell. Completion and isolated output SHALL be independent of terminal scrollback. Both text and JSON CLI formats SHALL return the command's exact nonzero exit code on completed execution.

#### Scenario: Executing a successful command preserves shell state
- **WHEN** an agent runs `taimux exec dev "export FOO=bar && cd /tmp && pwd"` followed by `taimux exec dev "echo $FOO"`
- **THEN** the first call outputs `/tmp` with exit code 0 and the second call outputs `bar` with exit code 0

#### Scenario: Propagating non-zero exit code from executed command
- **WHEN** an agent runs `taimux exec dev "sh -c 'echo fail >&2; exit 42'"` in text or JSON format
- **THEN** it receives captured output `fail`, the CLI exits with status 42, and JSON output includes `exit_code: 42`

#### Scenario: Command execution timeout
- **WHEN** an agent runs `taimux exec dev "sleep 60" --timeout 1s`
- **THEN** it stops waiting after one second and receives a timeout error, job ID, and available partial output; the command continues unless `--kill-on-timeout` was requested

#### Scenario: Unsupported shell execution is rejected safely
- **WHEN** the target pane is running an unsupported shell or is occupied by a TUI rather than the managed shell
- **THEN** `exec` fails before injecting a shell wrapper and identifies the supported interaction mode

### Requirement: Interactive keystroke injection for TUIs and REPLs
The system SHALL preserve `send <name> <keys...>` for named keys and existing text tokens and add `send <name> --text <text>` for explicit literal text. Literal mode SHALL preserve text without interpreting key names or tmux flags. Literal text and key-list modes SHALL be mutually exclusive, and `--enter` SHALL append one Enter key after the payload.

#### Scenario: Sending navigation keys and Enter to a TUI
- **WHEN** an agent runs `taimux send ui "Down" "Down" "Enter"`
- **THEN** two Down-arrow keystrokes followed by Enter reach the `ui` pane

#### Scenario: Sending text that resembles keys or options
- **WHEN** an agent uses literal mode to send `Enter`, `C-c`, `-X`, or multiline Unicode text
- **THEN** the requested text is transmitted as text without activating special keys or tmux command options

#### Scenario: Ambiguous input is rejected before transmission
- **WHEN** a caller supplies both literal text and a key list
- **THEN** validation fails and no keystrokes are injected

## ADDED Requirements

### Requirement: Exclusive command ownership of pane mutations
The system SHALL serialize mutations across CLI and MCP callers for the same immutable session. While a shell job owns the pane, unrelated exec, send, and mouse requests SHALL return `session_busy` with the owning job ID before injection. Status, capture, cancellation, and session termination SHALL remain available.

#### Scenario: A second command follows a timed-out running command
- **WHEN** a first command remains running after its caller's timeout and a second `exec` is requested
- **THEN** the second command is rejected as busy without entering a terminal input queue or creating a script that can later disappear before execution

#### Scenario: Interactive input is deliberately associated with a job
- **WHEN** a caller sends input with an explicit matching running `job_id`
- **THEN** the controller delivers it to that job; a mismatched job ID is rejected without input

#### Scenario: Concurrent mutations are atomic
- **WHEN** two clients concurrently send multi-key actions to an idle TUI
- **THEN** each action's input sequence is dispatched atomically relative to the other, while subsequent observation waits do not block emergency operations

### Requirement: Validation precedes terminal side effects
The system SHALL validate input mode, regular expressions, numeric limits, and screenshot options before dispatching any terminal action. A rejected request SHALL NOT partially modify the session. Validation errors SHALL identify the invalid field consistently across CLI and MCP.

#### Scenario: Invalid wait expression accompanies input
- **WHEN** a send or mouse request includes an invalid regular expression
- **THEN** it fails before sending keys or mouse events
