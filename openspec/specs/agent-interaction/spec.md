# agent-interaction Specification

## Purpose

Provides deterministic terminal interaction primitives for AI coding agents, including synchronous shell command execution with exit code and output isolation (`exec`), interactive keystroke injection with screen-settle and pattern waiting (`send`), and structured viewport state capture (`capture`).

## Requirements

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
The system SHALL provide `taimux capture <name>` returning viewport text, optional scrollback/styles, cursor and geometry metadata, foreground command, and optional screenshot path in text or JSON. Capture text SHALL be bounded and include truncation and continuation metadata when more text remains. Screenshot and cursor coordinates SHALL remain pane-relative.

#### Scenario: Capturing structured JSON state
- **WHEN** an agent runs `taimux capture ui --format json`
- **THEN** it receives `session`, `cols`, `rows`, `cursor_x`, `cursor_y`, `foreground_command`, and `text`, plus explicit pagination metadata when text is bounded

#### Scenario: Capturing scrollback lines above the viewport
- **WHEN** an agent runs `taimux capture ui --scrollback 100`
- **THEN** the selected snapshot contains up to 100 lines preceding the viewport and reports the actual `viewport_start_row` within that snapshot

#### Scenario: Capturing styled text spans without an image
- **WHEN** an agent requests `--styles --format json` for colored or inverted TUI rows
- **THEN** style spans use terminal cell column ranges and snapshot row positions, with page metadata locating returned text within that snapshot

#### Scenario: Printing saved screenshot path in text mode
- **WHEN** an agent runs `taimux capture ui --screenshot auto`
- **THEN** output includes the saved PNG path and dimensions, and any truncation/continuation marker remains distinguishable from terminal text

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

### Requirement: Bounded incremental capture reads
CLI `--max-bytes` and MCP `max_bytes` SHALL bound capture text, defaulting to 64 KiB with a maximum 1 MiB per page. Truncated responses SHALL return a snapshot ID, opaque continuation token, returned-text position, and `has_more`. Continuations SHALL read the same snapshot even if the live pane changes and SHALL NOT split UTF-8 or grapheme clusters.

#### Scenario: Continue reading a large capture
- **WHEN** a capture exceeds its budget and the caller supplies its `--cursor` or MCP `cursor` token on a later request
- **THEN** the next page contains the next part of the original snapshot without duplicates or gaps and independent of intervening terminal updates

#### Scenario: Continuation expires or targets another session
- **WHEN** a continuation token is expired, malformed, or used for another session identity
- **THEN** the system returns an explicit cursor error without silently capturing a different screen

#### Scenario: Budget cannot hold the next grapheme
- **WHEN** the next grapheme cluster is larger than the requested page budget
- **THEN** the request returns a field-specific budget error rather than an empty page with no progress or a split cluster

### Requirement: Bounded capture selection
The system SHALL accept at most 50,000 scrollback lines and reject negative values, invalid output budgets, and incompatible continuation options before capture. Selected capture snapshots SHALL have a 16 MiB text limit; hitting that limit SHALL report retained selection bounds and omitted content explicitly.

#### Scenario: Requested selection exceeds the snapshot limit
- **WHEN** the viewport and requested history contain more than 16 MiB of text
- **THEN** the snapshot retains the newest complete rows within the limit and reports omitted rows/bytes without claiming the selection is complete

#### Scenario: Continuation is combined with new capture options
- **WHEN** a continuation request also supplies a new scrollback, wait, screenshot, or styles selection
- **THEN** validation rejects the ambiguous request; only a page budget and output format can vary while reading an existing snapshot

### Requirement: Dead-pane and ended-session visibility across interaction commands
The system SHALL detect when a session's pane has exited (`pane_dead`) or when a recorded session has ended (`session_exit`), expose `pane_dead` and `exit_code` in capture metadata, fail mutations immediately with `session_ended`, and abort waits without timing out on stale screens.

#### Scenario: Capturing a kept dead pane returns the final screen with exit metadata
- **WHEN** an agent runs `taimux capture app --format json` (without wait flags) on a `--keep` session whose process exited with code `1`
- **THEN** the command succeeds and returns the preserved final screen text with `pane_dead: true` and `exit_code: 1`

#### Scenario: Capturing a kept dead pane in text mode annotates exit status
- **WHEN** an agent runs `taimux capture app` (without wait flags) on a `--keep` session whose process exited with code `1`
- **THEN** the output includes the preserved final screen and clearly reports that the session ended with exit code `1`

#### Scenario: Sending input to a dead pane fails immediately with session_ended
- **WHEN** an agent runs `taimux send app "hello" --enter`, `taimux click app 1 1`, or `taimux scroll app 1 1 down` against a session whose pane has exited with code `2`
- **THEN** the command fails immediately with error code `session_ended` and a message stating `session "app" ended (exit 2)` without injecting input

#### Scenario: Wait and capture synchronization stop immediately when the pane dies mid-wait
- **WHEN** an agent runs `taimux wait app --settle 5s --timeout 30s` or `taimux capture app --wait-for "ready" --timeout 30s` and the foreground process exits with code `137` after 1 second
- **THEN** the command stops polling immediately instead of waiting for the timeout, returning error code `session_ended` (`session "app" ended (exit 137)`) along with the final captured screen when available

#### Scenario: Ended non-kept recorded session reports session_ended instead of raw tmux errors
- **WHEN** a recorded session started without `--keep` exits on its own and an agent subsequently runs `taimux capture app`, `taimux wait app`, or `taimux send app "x"`
- **THEN** the system checks the session's recording timeline for `session_exit` and returns error code `session_ended` instead of raw tmux `"no server running"` or generic missing-session output

### Requirement: Configurable pause before Enter on send
The system SHALL accept `--enter-delay <duration>` on `taimux send` (requiring non-negative duration) to pause between transmitting the text or key payload and dispatching the trailing `Enter` key when `--enter` is set.

#### Scenario: Sending text with --enter and --enter-delay
- **WHEN** an agent runs `taimux send ui --text "hello" --enter --enter-delay 300ms`
- **THEN** the system transmits the literal text `hello`, waits 300 milliseconds, and then dispatches `Enter`

#### Scenario: Rejecting negative enter-delay before transmission
- **WHEN** an agent runs `taimux send ui --text "hello" --enter --enter-delay -10ms`
- **THEN** validation fails before any keystrokes are sent

### Requirement: Wait until pattern disappears with --wait-for-gone
The system SHALL support `--wait-for-gone <regex>` on `send`, `click`, `scroll`, `capture`, and `wait` so the command blocks until the viewport text no longer matches the regular expression, composable with `--settle`, `--wait-for`, `--wait-for-new`, and `--timeout`.

#### Scenario: Waiting for a spinner or thinking indicator to disappear
- **WHEN** the viewport currently shows `"Thinking..."` and an agent runs `taimux wait ui --wait-for-gone "Thinking\\.\\.\\." --timeout 30s`
- **THEN** the command blocks while `"Thinking..."` remains visible and returns the updated viewport once `"Thinking..."` disappears

#### Scenario: Combining --wait-for-gone with --settle
- **WHEN** an agent runs `taimux send ui --text "explain" --enter --wait-for-gone "⠋|⠙|⠹|⠸" --settle 500ms --timeout 60s`
- **THEN** the command returns only after the spinner pattern is absent and the viewport remains unchanged for 500 milliseconds

#### Scenario: Invalid --wait-for-gone regex fails before terminal side effects
- **WHEN** an agent supplies an invalid `--wait-for-gone` regular expression on `send` or `click`
- **THEN** validation fails before injecting any keys or mouse events

### Requirement: Text noise reduction with --trim and text-level --region
The system SHALL support `--trim` on `taimux capture` to omit blank lines and border-only lines (box-drawing or separator-only rows) from returned text, and SHALL apply `--region col,row,w,h` to crop captured viewport text even when `--screenshot` is not requested.

#### Scenario: Trimming blank and border-only lines from capture output
- **WHEN** an agent runs `taimux capture ui --trim` on a TUI containing box borders (`┌───┐`, `│   │`, `└───┘`) and blank padding rows
- **THEN** blank lines and border-only lines are excluded while content lines remain intact

#### Scenario: Cropping captured text to a viewport region without a screenshot
- **WHEN** an agent runs `taimux capture ui --region 0,0,80,36` on a 120x36 session with a right-hand side panel starting at column 80
- **THEN** the returned text contains only columns 0..79 of rows 0..35, excluding the side panel, without requiring `--screenshot`

#### Scenario: Rejecting out-of-bounds text region before capture
- **WHEN** an agent runs `taimux capture ui --region 100,0,40,10` on a 120x36 session
- **THEN** validation fails with a region bounds error

### Requirement: Regex-targeted mouse clicking
The system SHALL support `taimux click <name> --match <regex>` (mutually exclusive with positional `<col> <row>` coordinates) with optional `--index <n>` (0-based, default 0) and `--offset <dx,dy>` (default `0,0`) to resolve a visible viewport text match to 0-based cell coordinates and click that location.

#### Scenario: Clicking a matched input prompt without computing coordinates
- **WHEN** an agent runs `taimux click ui --match "Ask anything\\.\\.\\."` while `"Ask anything..."` appears at row 32, column 4
- **THEN** the system resolves `(4, 32)` (adjusted by any `--offset`), validates viewport bounds, dispatches the SGR click sequence there, and returns the updated viewport state

#### Scenario: Clicking a specific occurrence with --index and --offset
- **WHEN** `"Submit"` appears twice on screen and an agent runs `taimux click ui --match "Submit" --index 1 --offset 2,0`
- **THEN** the system clicks 2 columns to the right of the start of the second `"Submit"` match

#### Scenario: Rejecting ambiguous or unmatched click target
- **WHEN** an agent supplies both positional `<col> <row>` and `--match`, or `--match` matches no visible text in the viewport
- **THEN** the command fails with a clear validation or match-not-found error without dispatching mouse events
