# agent-interaction Specification

## Purpose

Provides deterministic terminal interaction primitives for AI coding agents, including synchronous shell command execution with exit code and output isolation (`exec`), interactive keystroke injection with screen-settle and pattern waiting (`send`), and structured viewport state capture (`capture`).

## Requirements

### Requirement: Synchronous shell execution with exit code and isolated output
The system SHALL provide a `taimux exec <name> "<command>"` command that runs a shell command inside the named session's stateful shell, blocks until completion using `tmux wait-for` synchronization, captures only the output produced by that command, and returns the command's exact exit code.

#### Scenario: Executing a successful command preserves shell state
- **WHEN** an agent runs `taimux exec dev "export FOO=bar && cd /tmp && pwd"` followed by `taimux exec dev "echo $FOO"`
- **THEN** the first call outputs `/tmp` with exit code 0 and the second call outputs `bar` with exit code 0

#### Scenario: Propagating non-zero exit code from executed command
- **WHEN** an agent runs `taimux exec dev "sh -c 'echo fail >&2; exit 42'"`
- **THEN** the system returns the captured output `fail` and exits with status code 42 (or includes `"exit_code": 42` in JSON output)

#### Scenario: Command execution timeout
- **WHEN** an agent runs `taimux exec dev "sleep 60" --timeout 1s`
- **THEN** the system aborts waiting after 1 second, optionally sends an interrupt signal if `--kill-on-timeout` is set, and returns a timeout error along with partial output captured so far

### Requirement: Interactive keystroke injection for TUIs and REPLs
The system SHALL provide a `taimux send <name> <keys...>` command that sends literal text and named special keys (such as `Enter`, `Escape`, `Up`, `Down`, `Tab`, `C-c`) into the target pane without wrapping them in a shell marker protocol.

#### Scenario: Sending navigation keys and Enter to a TUI
- **WHEN** an agent runs `taimux send ui "Down" "Down" "Enter"`
- **THEN** the system dispatches two Down-arrow keystrokes followed by Enter to the `ui` session pane

### Requirement: Screen settle and pattern waiting after interaction
The system SHALL support `--settle <duration>` and `--wait-for <regex>` (with `--timeout <duration>`) on `send` and `capture` so the command blocks until either the terminal screen remains unchanged for the settle duration or the visible viewport text matches the regular expression.

#### Scenario: Waiting for TUI screen to settle after keypress
- **WHEN** an agent runs `taimux send ui "j" --settle 250ms`
- **THEN** the command waits until the pane's rendered output stops changing for 250 milliseconds before returning the updated viewport state

#### Scenario: Waiting for a specific prompt or pattern
- **WHEN** an agent runs `taimux send repl "2 + 2" --enter --wait-for "^>>> "`
- **THEN** the command blocks until a line matching `^>>> ` appears in the pane before returning

### Requirement: Structured viewport state capture
The system SHALL provide a `taimux capture <name>` command (and optional automatic capture after `send`) that returns the current visible screen text, cursor coordinates (`cursor_x`, `cursor_y`), viewport size (`cols`, `rows`), foreground command name, and optional screenshot path in either plain text or JSON (`--format json`).

#### Scenario: Capturing structured JSON state
- **WHEN** an agent runs `taimux capture ui --format json`
- **THEN** the system outputs a JSON object containing `session`, `cols`, `rows`, `cursor_x`, `cursor_y`, `foreground_command`, and `text`
