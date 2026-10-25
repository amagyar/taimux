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
The system SHALL support `--settle <duration>`, `--wait-for <regex>`, and `--wait-for-new <regex>` (with `--timeout <duration>`) on `send`, `click`, `scroll`, `capture`, and `wait` so the command blocks until the screen remains unchanged for the settle duration (after at least one non-blank frame has rendered) or the viewport matches the regex (or a newly appearing match beyond the pre-action baseline for `--wait-for-new`).

#### Scenario: Waiting for TUI screen to settle after keypress
- **WHEN** an agent runs `taimux send ui "j" --settle 250ms`
- **THEN** the command waits until the pane's rendered output stops changing for 250 milliseconds before returning the updated viewport state

#### Scenario: Waiting for a specific prompt or pattern
- **WHEN** an agent runs `taimux send repl "2 + 2" --enter --wait-for "^>>> "`
- **THEN** the command blocks until a line matching `^>>> ` appears in the pane before returning

#### Scenario: Waiting for a new occurrence of a pattern that was already on screen
- **WHEN** the viewport already contains `"And now?"` from an earlier turn and an agent runs `taimux send chat "next question" --enter --wait-for-new "And now\\?"`
- **THEN** the command ignores the pre-existing match and blocks until the viewport changes and a new occurrence of `"And now?"` appears

#### Scenario: Settle waits for first non-blank frame during slow TUI startup
- **WHEN** an agent starts a slow-loading TUI and runs `taimux capture ui --settle 500ms --timeout 5s` while the screen is initially blank for 1 second before drawing
- **THEN** the system does not complete the settle timer while the viewport is blank and returns only after non-blank content appears and remains stable for 500ms

### Requirement: Structured viewport state capture
The system SHALL provide a `taimux capture <name>` command that returns the current visible screen text (plus optional `--scrollback <lines>` history and `--styles` ANSI style spans), cursor coordinates (`cursor_x`, `cursor_y`), viewport size (`cols`, `rows`), foreground command name, and optional screenshot path in either plain text (printing the saved screenshot path and dimensions when `--screenshot` is used) or JSON (`--format json`).

#### Scenario: Capturing structured JSON state
- **WHEN** an agent runs `taimux capture ui --format json`
- **THEN** the system outputs a JSON object containing `session`, `cols`, `rows`, `cursor_x`, `cursor_y`, `foreground_command`, and `text`

#### Scenario: Capturing scrollback lines above the viewport
- **WHEN** an agent runs `taimux capture ui --scrollback 100`
- **THEN** the returned text includes up to 100 lines of scrollback history preceding the visible viewport

#### Scenario: Capturing styled text spans without an image
- **WHEN** an agent runs `taimux capture ui --styles --format json` on a pane with colored/inverted TUI rows
- **THEN** the output includes structured style spans with line index, column range, text, and non-default `fg`, `bg`, `bold`, `inverse`, or `underline` attributes

#### Scenario: Printing saved screenshot path in text mode
- **WHEN** an agent runs `taimux capture ui --screenshot auto` in default text format
- **THEN** the output includes the saved PNG file path and dimensions so the agent can open the file without guessing its generated name

### Requirement: Intentional session pause and synchronization via taimux wait
The system SHALL provide a `taimux wait <name>` command that accepts `--for <duration>`, `--wait-for <regex>`, `--wait-for-new <regex>`, and `--settle <duration>` (with `--timeout <duration>`) to pause or synchronize with a session and record a `"wait"` event in `events.jsonl` when flight recording is enabled.

#### Scenario: Pausing for a fixed duration with taimux wait
- **WHEN** an agent runs `taimux wait ui --for 500ms` on a recorded session
- **THEN** the command waits 500 milliseconds, returns the current viewport state, and appends a `"wait"` event to `events.jsonl`

### Requirement: Coordinate-based mouse click and drag interaction
The system SHALL provide a `taimux click <name> <col> <row>` command that validates 0-based `(col, row)` coordinates against the session's viewport dimensions and dispatches 1-based SGR 1006 mouse press/release sequences (`\x1b[<Cb;Cx;CyM` and `\x1b[<Cb;Cx;Cym`) for `left`, `right`, or `middle` buttons, optional `--double` clicks, and optional `--drag-to <col>,<row>` motion sequences, followed by optional `--settle` or `--wait-for` synchronization.

#### Scenario: Clicking a TUI button at ruler coordinates
- **WHEN** an agent runs `taimux click ui 24 8 --settle 200ms` on a 120x36 session
- **THEN** the system injects the 1-based SGR left-click press and release sequence `\x1b[<0;25;9M\x1b[<0;25;9m` into the pane, waits for the screen to settle for 200ms, and returns the updated viewport state

#### Scenario: Dragging between two viewport coordinates
- **WHEN** an agent runs `taimux click ui 10 5 --drag-to 30,5`
- **THEN** the system sends SGR left button press at `(11, 6)`, motion event `\x1b[<32;31;6M` to `(31, 6)`, and button release `\x1b[<0;31;6m` at `(31, 6)`

#### Scenario: Rejecting out-of-bounds mouse coordinates
- **WHEN** an agent runs `taimux click ui 150 40` on a 120x36 session
- **THEN** the system returns a non-zero exit code with an error indicating that `(150, 40)` is outside the `120x36` viewport bounds

### Requirement: Coordinate-based mouse wheel scrolling
The system SHALL provide a `taimux scroll <name> <col> <row> <up|down>` command that dispatches SGR 1006 scroll wheel events (`Cb=64` for up, `Cb=65` for down) repeated `--lines <n>` times (default 3) at the specified 0-based `(col, row)` cell coordinate, followed by optional `--settle` or `--wait-for` synchronization.

#### Scenario: Scrolling a TUI list downward
- **WHEN** an agent runs `taimux scroll ui 15 10 down --lines 2 --settle 150ms`
- **THEN** the system dispatches two SGR scroll-down sequences (`\x1b[<65;16;11M`) to the `ui` session pane and waits for the viewport to settle
