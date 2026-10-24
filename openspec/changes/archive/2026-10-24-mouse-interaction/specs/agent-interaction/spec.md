# Spec Delta

## ADDED Requirements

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
