# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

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
