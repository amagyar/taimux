package monitor

import (
	"fmt"
	"image/color"
	"strings"

	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
)

// PreviewViewport describes the visible crop window over a session's locked viewport.
type PreviewViewport struct {
	Cols        int
	Rows        int
	VisibleCols int
	VisibleRows int
	PanCol      int
	PanRow      int
	Clipped     bool
}

type cellStyle struct {
	fgDefault bool
	bgDefault bool
	fg        color.RGBA
	bg        color.RGBA
	bold      bool
	dim       bool
	italic    bool
	underline bool
	inverse   bool
}

// RenderPreviewLines parses a session CaptureResult into a safe 2D cell grid
// using internal/render, crops/pans it to (viewWidth, viewHeight), and re-emits
// only sanitized SGR attributes and printable characters.
func RenderPreviewLines(capture *tmux.CaptureResult, viewWidth, viewHeight, panCol, panRow int) ([]string, PreviewViewport) {
	if viewWidth <= 0 || viewHeight <= 0 {
		return nil, PreviewViewport{}
	}
	if capture == nil {
		lines := make([]string, viewHeight)
		blank := strings.Repeat(" ", viewWidth)
		for i := range lines {
			lines[i] = blank
		}
		return lines, PreviewViewport{VisibleCols: viewWidth, VisibleRows: viewHeight}
	}

	cols := capture.Cols
	rows := capture.Rows
	if cols <= 0 {
		cols = viewWidth
	}
	if rows <= 0 {
		rows = viewHeight
	}

	raw := capture.ANSI
	if raw == "" {
		raw = capture.Text
	}
	theme := render.DraculaTheme()
	grid := render.ParseANSI(raw, cols, rows, theme)

	maxPanCol := max(0, grid.Cols-viewWidth)
	maxPanRow := max(0, grid.Rows-viewHeight)
	if panCol < 0 {
		panCol = 0
	}
	if panCol > maxPanCol {
		panCol = maxPanCol
	}
	if panRow < 0 {
		panRow = 0
	}
	if panRow > maxPanRow {
		panRow = maxPanRow
	}

	visCols := min(viewWidth, grid.Cols-panCol)
	visRows := min(viewHeight, grid.Rows-panRow)
	vp := PreviewViewport{
		Cols:        grid.Cols,
		Rows:        grid.Rows,
		VisibleCols: visCols,
		VisibleRows: visRows,
		PanCol:      panCol,
		PanRow:      panRow,
		Clipped:     grid.Cols > viewWidth || grid.Rows > viewHeight,
	}

	lines := make([]string, viewHeight)
	defaultStyle := cellStyle{fgDefault: true, bgDefault: true}

	for r := 0; r < viewHeight; r++ {
		srcRow := panRow + r
		if srcRow >= grid.Rows {
			lines[r] = strings.Repeat(" ", viewWidth)
			continue
		}

		var sb strings.Builder
		curStyle := defaultStyle
		col := 0
		for col < viewWidth {
			srcCol := panCol + col
			if srcCol >= grid.Cols {
				if curStyle != defaultStyle {
					sb.WriteString("\x1b[0m")
					curStyle = defaultStyle
				}
				sb.WriteString(strings.Repeat(" ", viewWidth-col))
				break
			}

			cell := grid.Cells[srcRow][srcCol]
			if cell.Continuation {
				// Left crop split a wide glyph: emit a single space in default style.
				if curStyle != defaultStyle {
					sb.WriteString("\x1b[0m")
					curStyle = defaultStyle
				}
				sb.WriteByte(' ')
				col++
				continue
			}

			w := cell.CellWidth()
			if w <= 0 {
				w = 1
			}
			if col+w > viewWidth {
				// Right crop would overflow a wide glyph: emit padding spaces.
				if curStyle != defaultStyle {
					sb.WriteString("\x1b[0m")
					curStyle = defaultStyle
				}
				sb.WriteString(strings.Repeat(" ", viewWidth-col))
				break
			}

			nextStyle := styleFromCell(cell, theme)
			if nextStyle != curStyle {
				writeSafeSGR(&sb, nextStyle)
				curStyle = nextStyle
			}
			text := sanitizeCellText(cell.Text())
			if text == "" {
				text = " "
			}
			sb.WriteString(text)
			col += w
		}
		if curStyle != defaultStyle {
			sb.WriteString("\x1b[0m")
		}
		lines[r] = sb.String()
	}

	return lines, vp
}

func styleFromCell(c render.Cell, theme render.Theme) cellStyle {
	return cellStyle{
		fgDefault: c.FG == theme.DefaultFG,
		bgDefault: c.BG == theme.DefaultBG,
		fg:        c.FG,
		bg:        c.BG,
		bold:      c.Bold,
		dim:       c.Dim,
		italic:    c.Italic,
		underline: c.Underline,
		inverse:   c.Inverse,
	}
}

func writeSafeSGR(sb *strings.Builder, st cellStyle) {
	sb.WriteString("\x1b[0")
	if st.bold {
		sb.WriteString(";1")
	}
	if st.dim {
		sb.WriteString(";2")
	}
	if st.italic {
		sb.WriteString(";3")
	}
	if st.underline {
		sb.WriteString(";4")
	}
	if st.inverse {
		sb.WriteString(";7")
	}
	if !st.fgDefault {
		fmt.Fprintf(sb, ";38;2;%d;%d;%d", st.fg.R, st.fg.G, st.fg.B)
	}
	if !st.bgDefault {
		fmt.Fprintf(sb, ";48;2;%d;%d;%d", st.bg.R, st.bg.G, st.bg.B)
	}
	sb.WriteByte('m')
}

// sanitizeCellText strips any C0/C1 control characters (including ESC/BEL/OSC)
// so untrusted session output can never inject raw terminal escapes.
func sanitizeCellText(s string) string {
	if s == "" {
		return ""
	}
	clean := true
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var sb strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}
