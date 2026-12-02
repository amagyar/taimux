# Spec Delta

## MODIFIED Requirements

### Requirement: Native ANSI terminal grid to PNG rasterization
The system SHALL parse ANSI-escaped pane output into a terminal-cell grid preserving 16-color, 256-color, TrueColor, and text styles, then render PNG without external image binaries. Grapheme clusters SHALL occupy their terminal cell widths, combining marks SHALL NOT advance columns, and wide continuation cells SHALL NOT shift subsequent text.

#### Scenario: Rendering a colored TUI pane to PNG
- **WHEN** an agent runs `taimux capture ui --screenshot /tmp/ui.png`
- **THEN** the PNG preserves foreground/background colors and bold, dim, italic, underline, and inverse attributes at their terminal positions

#### Scenario: Wide characters preserve following columns
- **WHEN** a pane displays `A界B`
- **THEN** `A` occupies column 0, `界` occupies columns 1 and 2, and `B` begins at column 3 in the screenshot and style metadata

#### Scenario: Combining characters do not advance columns
- **WHEN** a pane displays `AéB` with the accent represented as a combining mark
- **THEN** the accent is associated with the `e` at column 1 and `B` begins at column 2

#### Scenario: Emoji sequences follow the terminal width policy
- **WHEN** a pane displays emoji variation selectors or a joined emoji sequence
- **THEN** screenshot text, style spans, cursor overlays, and rulers use the same cell positions as the supported tmux configuration

## ADDED Requirements

### Requirement: Viewport screenshots remain independent of scrollback
Screenshots, crop coordinates, cursor coordinates, and mouse targets SHALL remain relative to the visible pane. Requesting textual scrollback SHALL NOT replace the image's first visible row with historical rows or shift cursor/ruler coordinates.

#### Scenario: Screenshot accompanies historical text
- **WHEN** a caller requests 100 lines of scrollback and a screenshot
- **THEN** response text can include history while the image shows the current viewport and its cursor at the unchanged pane-relative coordinates

#### Scenario: Crop intersects a wide glyph
- **WHEN** a crop starts or ends inside the cells occupied by a wide glyph
- **THEN** the image clips that glyph to the requested cell rectangle without moving adjacent characters or inventing a glyph in a continuation cell

### Requirement: Validated raster resource limits
Before allocating an image, the system SHALL reject non-finite or out-of-range scale/font settings, invalid crop geometry, arithmetic overflow, and output dimensions above 16 million pixels. Scale SHALL be between 0.25 and 4; font size SHALL be between 6 and 48 points. CLI and MCP SHALL return the same field-specific errors.

#### Scenario: Excessive raster allocation is requested
- **WHEN** scale or geometry would exceed the pixel limit or overflow size calculations
- **THEN** the request fails before image allocation and the process remains available for subsequent valid requests

#### Scenario: Region lies outside the viewport
- **WHEN** a crop rectangle is partly or wholly outside the pane
- **THEN** validation returns a bounds error instead of silently clamping the crop to another region
