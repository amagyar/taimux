# Spec Delta

## ADDED Requirements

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
