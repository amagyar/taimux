# terminal-screenshot Specification

## Purpose

Renders terminal panes directly to PNG images using a fast built-in Go ANSI/VT cell grid rasterizer with procedural TUI primitives, local and embedded Nerd Font resolution, synthetic cursor highlighting, and optional coordinate rulers.

## Requirements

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

### Requirement: Procedural rendering for TUI geometric primitives
The system SHALL procedurally draw Unicode box-drawing (`U+2500`–`U+257F`), block elements (`U+2580`–`U+259F`), Braille patterns (`U+2800`–`U+28FF`), and Powerline triangles (`U+E0B0`–`U+E0B3`) to exact cell boundaries so borders, progress bars, charts, and statuslines render with zero inter-cell gaps.

#### Scenario: Rendering box-drawing borders and Powerline segments
- **WHEN** a terminal pane contains TUI borders (`┌─┐│└┘`) or Powerline status segments (`\ue0b0`)
- **THEN** the generated PNG renders continuous lines and filled triangles aligned flush to each cell's pixel bounding box

### Requirement: Multi-stage Nerd Font and terminal font resolution
The system SHALL resolve font glyphs through a fallback chain consisting of (1) user-configured or auto-discovered local Nerd Fonts / terminal emulator fonts, (2) an embedded monospace base font paired with an embedded Symbols Nerd Font fallback for Private Use Area icons, and (3) OS system fallback fonts.

#### Scenario: Auto-discovering local Nerd Font on macOS or Linux
- **WHEN** a user has a `*NerdFontMono*.ttf` font installed in `~/Library/Fonts` or `~/.local/share/fonts` and takes a screenshot
- **THEN** the rasterizer automatically loads that font for primary text and Nerd Font glyph rendering

#### Scenario: Headless environment falls back to embedded Nerd Font symbols
- **WHEN** `taimux` renders a screenshot containing Nerd Font icons (such as folder, git branch, or devicon glyphs) on a system with no local Nerd Fonts installed
- **THEN** the rasterizer renders those icons using its embedded fallback font instead of missing-glyph tofu boxes

### Requirement: Synthetic cursor highlight and coordinate ruler overlay
The system SHALL support rendering a visible highlight at the active cursor position (`cursor_x`, `cursor_y`) when the pane cursor is visible, and SHALL support an optional `--ruler` flag (or config setting) that draws row and column indices along the image perimeter.

#### Scenario: Screenshot includes cursor position and coordinate ruler
- **WHEN** an agent runs `taimux capture ui --screenshot /tmp/ui.png --ruler`
- **THEN** the output PNG highlights the cell at `(cursor_x, cursor_y)` and displays numbered row and column coordinate markers around the terminal border

### Requirement: Cell-region cropping and scaling for terminal screenshots
The system SHALL support `--region <col>,<row>,<w>,<h>` (0-based cell coordinates) and `--scale <factor>` on screenshot-producing commands so agents can capture a cropped sub-rectangle of the terminal grid (such as a dialog or status bar) and scale the resulting PNG image dimensions.

#### Scenario: Cropping a screenshot to a specific cell region and scaling it up
- **WHEN** an agent runs `taimux capture ui --screenshot /tmp/dialog.png --region 10,5,40,12 --scale 2` on a 120x36 session
- **THEN** the system renders only the `40x12` cell sub-grid starting at `(10, 5)` and scales the output PNG dimensions by 2x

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
