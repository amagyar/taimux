# terminal-screenshot Specification

## Purpose

Renders terminal panes directly to PNG images using a fast built-in Go ANSI/VT cell grid rasterizer with procedural TUI primitives, local and embedded Nerd Font resolution, synthetic cursor highlighting, and optional coordinate rulers.

## Requirements

### Requirement: Native ANSI terminal grid to PNG rasterization
The system SHALL parse ANSI-escaped pane output (`tmux capture-pane -e -p`) into a 2D cell grid with 16-color, 256-color, and 24-bit TrueColor attributes plus text styles (bold, dim, italic, underline, inverse) and rasterize it directly to a PNG file without requiring external image binaries.

#### Scenario: Rendering a colored TUI pane to PNG
- **WHEN** an agent runs `taimux capture ui --screenshot /tmp/ui.png`
- **THEN** the system writes a valid PNG image at `/tmp/ui.png` preserving the pane's foreground colors, background colors, and text styles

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
