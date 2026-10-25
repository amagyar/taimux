# agent-interaction Specification

## MODIFIED Requirements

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

## ADDED Requirements

### Requirement: Intentional session pause and synchronization via taimux wait
The system SHALL provide a `taimux wait <name>` command that accepts `--for <duration>`, `--wait-for <regex>`, `--wait-for-new <regex>`, and `--settle <duration>` (with `--timeout <duration>`) to pause or synchronize with a session and record a `"wait"` event in `events.jsonl` when flight recording is enabled.

#### Scenario: Pausing for a fixed duration with taimux wait
- **WHEN** an agent runs `taimux wait ui --for 500ms` on a recorded session
- **THEN** the command waits 500 milliseconds, returns the current viewport state, and appends a `"wait"` event to `events.jsonl`
