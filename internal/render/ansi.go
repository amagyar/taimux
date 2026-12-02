package render

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Theme defines the terminal color palette for default FG/BG, cursor, and 16 base ANSI colors.
type Theme struct {
	Name      string
	DefaultFG color.RGBA
	DefaultBG color.RGBA
	CursorBG  color.RGBA
	CursorFG  color.RGBA
	Palette16 [16]color.RGBA
}

// DraculaTheme returns the Dracula terminal color palette.
func DraculaTheme() Theme {
	return Theme{
		Name:      "dracula",
		DefaultFG: color.RGBA{R: 0xF8, G: 0xF8, B: 0xF2, A: 0xFF},
		DefaultBG: color.RGBA{R: 0x28, G: 0x2A, B: 0x36, A: 0xFF},
		CursorBG:  color.RGBA{R: 0xFF, G: 0x79, B: 0xC6, A: 0xFF},
		CursorFG:  color.RGBA{R: 0x28, G: 0x2A, B: 0x36, A: 0xFF},
		Palette16: [16]color.RGBA{
			{0x21, 0x22, 0x2C, 0xFF}, // 0 Black
			{0xFF, 0x55, 0x55, 0xFF}, // 1 Red
			{0x50, 0xFA, 0x7B, 0xFF}, // 2 Green
			{0xF1, 0xFA, 0x8C, 0xFF}, // 3 Yellow
			{0xBD, 0x93, 0xF9, 0xFF}, // 4 Blue
			{0xFF, 0x79, 0xC6, 0xFF}, // 5 Magenta
			{0x8B, 0xE9, 0xFD, 0xFF}, // 6 Cyan
			{0xF8, 0xF8, 0xF2, 0xFF}, // 7 White
			{0x62, 0x72, 0xA4, 0xFF}, // 8 Bright Black
			{0xFF, 0x6E, 0x6E, 0xFF}, // 9 Bright Red
			{0x69, 0xFF, 0x94, 0xFF}, // 10 Bright Green
			{0xFF, 0xFF, 0xA5, 0xFF}, // 11 Bright Yellow
			{0xD6, 0xAC, 0xFF, 0xFF}, // 12 Bright Blue
			{0xFF, 0x92, 0xDF, 0xFF}, // 13 Bright Magenta
			{0xA4, 0xFF, 0xFF, 0xFF}, // 14 Bright Cyan
			{0xFF, 0xFF, 0xFF, 0xFF}, // 15 Bright White
		},
	}
}

// MonokaiTheme returns the Monokai terminal color palette.
func MonokaiTheme() Theme {
	return Theme{
		Name:      "monokai",
		DefaultFG: color.RGBA{R: 0xF8, G: 0xF8, B: 0xF2, A: 0xFF},
		DefaultBG: color.RGBA{R: 0x27, G: 0x28, B: 0x22, A: 0xFF},
		CursorBG:  color.RGBA{R: 0xA6, G: 0xE2, B: 0x2E, A: 0xFF},
		CursorFG:  color.RGBA{R: 0x27, G: 0x28, B: 0x22, A: 0xFF},
		Palette16: [16]color.RGBA{
			{0x27, 0x28, 0x22, 0xFF}, // 0 Black
			{0xF9, 0x26, 0x72, 0xFF}, // 1 Red
			{0xA6, 0xE2, 0x2E, 0xFF}, // 2 Green
			{0xF4, 0xBF, 0x75, 0xFF}, // 3 Yellow
			{0x66, 0xD9, 0xEF, 0xFF}, // 4 Blue
			{0xAE, 0x81, 0xFF, 0xFF}, // 5 Magenta
			{0xA1, 0xEF, 0xE4, 0xFF}, // 6 Cyan
			{0xF8, 0xF8, 0xF2, 0xFF}, // 7 White
			{0x75, 0x71, 0x5E, 0xFF}, // 8 Bright Black
			{0xF9, 0x26, 0x72, 0xFF}, // 9 Bright Red
			{0xA6, 0xE2, 0x2E, 0xFF}, // 10 Bright Green
			{0xF4, 0xBF, 0x75, 0xFF}, // 11 Bright Yellow
			{0x66, 0xD9, 0xEF, 0xFF}, // 12 Bright Blue
			{0xAE, 0x81, 0xFF, 0xFF}, // 13 Bright Magenta
			{0xA1, 0xEF, 0xE4, 0xFF}, // 14 Bright Cyan
			{0xF9, 0xF8, 0xF5, 0xFF}, // 15 Bright White
		},
	}
}

// LightTheme returns a high-contrast light terminal color palette.
func LightTheme() Theme {
	return Theme{
		Name:      "light",
		DefaultFG: color.RGBA{R: 0x24, G: 0x29, B: 0x2E, A: 0xFF},
		DefaultBG: color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		CursorBG:  color.RGBA{R: 0x03, G: 0x66, B: 0xD6, A: 0xFF},
		CursorFG:  color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		Palette16: [16]color.RGBA{
			{0x24, 0x29, 0x2E, 0xFF}, // 0 Black
			{0xD7, 0x3A, 0x49, 0xFF}, // 1 Red
			{0x22, 0x86, 0x3A, 0xFF}, // 2 Green
			{0xB0, 0x88, 0x00, 0xFF}, // 3 Yellow
			{0x03, 0x66, 0xD6, 0xFF}, // 4 Blue
			{0x6F, 0x42, 0xC1, 0xFF}, // 5 Magenta
			{0x1B, 0x7C, 0x83, 0xFF}, // 6 Cyan
			{0x6A, 0x73, 0x7D, 0xFF}, // 7 White
			{0x58, 0x60, 0x69, 0xFF}, // 8 Bright Black
			{0xCB, 0x24, 0x31, 0xFF}, // 9 Bright Red
			{0x28, 0xA7, 0x45, 0xFF}, // 10 Bright Green
			{0xDB, 0xAB, 0x09, 0xFF}, // 11 Bright Yellow
			{0x21, 0x88, 0xFF, 0xFF}, // 12 Bright Blue
			{0x8A, 0x63, 0xD2, 0xFF}, // 13 Bright Magenta
			{0x31, 0x92, 0xAA, 0xFF}, // 14 Bright Cyan
			{0x95, 0x9D, 0xA5, 0xFF}, // 15 Bright White
		},
	}
}

// ResolveTheme returns the named theme, defaulting to Dracula.
func ResolveTheme(name string) Theme {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "monokai":
		return MonokaiTheme()
	case "light":
		return LightTheme()
	default:
		return DraculaTheme()
	}
}

// Cell represents a single styled terminal cell in a viewport grid.
// A leading cell stores its full Grapheme cluster and occupied Width (1 or 2).
// Wide characters place a Continuation cell (Width=0, Continuation=true) in the
// trailing column(s) so cell indices always match tmux terminal columns.
type Cell struct {
	Rune         rune
	Grapheme     string
	Width        int
	Continuation bool
	CroppedLead  *Cell
	FG           color.RGBA
	BG           color.RGBA
	Bold         bool
	Dim          bool
	Italic       bool
	Underline    bool
	Inverse      bool
}

// Text returns the cell's grapheme string, or "" for continuation cells.
func (c Cell) Text() string {
	if c.Continuation {
		return ""
	}
	if c.Grapheme != "" {
		return c.Grapheme
	}
	if c.Rune == 0 {
		return ""
	}
	return string(c.Rune)
}

// CellWidth returns the terminal column width occupied by this cell (0 for continuation cells).
func (c Cell) CellWidth() int {
	if c.Continuation {
		return 0
	}
	if c.Width > 0 {
		return c.Width
	}
	return 1
}

// EffectiveColors returns the foreground and background colors after applying Inverse and Dim attributes.
func (c Cell) EffectiveColors() (color.RGBA, color.RGBA) {
	fg, bg := c.FG, c.BG
	if c.Inverse {
		fg, bg = bg, fg
	}
	if c.Dim {
		fg = color.RGBA{
			R: uint8((uint16(fg.R) + uint16(bg.R)) / 2),
			G: uint8((uint16(fg.G) + uint16(bg.G)) / 2),
			B: uint8((uint16(fg.B) + uint16(bg.B)) / 2),
			A: 0xFF,
		}
	}
	return fg, bg
}

// CellGrid represents a 2D terminal screen buffer of size Cols x Rows.
type CellGrid struct {
	Cols          int
	Rows          int
	OffsetCol     int
	OffsetRow     int
	Cells         [][]Cell
	CursorX       int
	CursorY       int
	CursorVisible bool
	Theme         Theme
}

// NewCellGrid allocates a Cols x Rows grid initialized with space characters and theme default colors.
func NewCellGrid(cols, rows int, theme Theme) *CellGrid {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	cells := make([][]Cell, rows)
	for r := 0; r < rows; r++ {
		row := make([]Cell, cols)
		for c := 0; c < cols; c++ {
			row[c] = Cell{
				Rune:     ' ',
				Grapheme: " ",
				Width:    1,
				FG:       theme.DefaultFG,
				BG:       theme.DefaultBG,
			}
		}
		cells[r] = row
	}
	return &CellGrid{
		Cols:          cols,
		Rows:          rows,
		Cells:         cells,
		CursorVisible: true,
		Theme:         theme,
	}
}

// ParseANSI parses `tmux capture-pane -e -p` ANSI output into a 2D CellGrid
// using the pinned grapheme segmentation and terminal cell-width policy.
func ParseANSI(input string, cols, rows int, theme Theme) *CellGrid {
	grid := NewCellGrid(cols, rows, theme)
	curStyle := Cell{
		Rune:     ' ',
		Grapheme: " ",
		Width:    1,
		FG:       theme.DefaultFG,
		BG:       theme.DefaultBG,
	}

	row := 0
	col := 0
	lastLeadCol := -1
	i := 0
	n := len(input)

	for i < n && row < grid.Rows {
		b := input[i]
		if b == '\r' {
			col = 0
			lastLeadCol = -1
			i++
			continue
		}
		if b == '\n' {
			row++
			col = 0
			lastLeadCol = -1
			i++
			continue
		}
		if b == '\t' {
			nextStop := ((col / 8) + 1) * 8
			for col < nextStop && col < grid.Cols {
				cell := curStyle
				cell.Rune = ' '
				cell.Grapheme = " "
				cell.Width = 1
				cell.Continuation = false
				grid.Cells[row][col] = cell
				lastLeadCol = col
				col++
			}
			i++
			continue
		}
		if b == 0x1b && i+1 < n {
			next := input[i+1]
			if next == '[' {
				// CSI sequence: ESC [ <params> <final byte 0x40..0x7E>
				j := i + 2
				for j < n && (input[j] < 0x40 || input[j] > 0x7E) {
					j++
				}
				if j < n {
					finalByte := input[j]
					params := input[i+2 : j]
					switch finalByte {
					case 'm':
						applySGR(&curStyle, params, theme)
					case 'C': // Cursor forward
						nAdv := 1
						if params != "" {
							if v, err := strconv.Atoi(params); err == nil && v > 0 {
								nAdv = v
							}
						}
						col += nAdv
						if col >= grid.Cols {
							col = grid.Cols - 1
						}
						lastLeadCol = -1
					case 'K': // Erase in line
						for c := col; c < grid.Cols; c++ {
							cell := curStyle
							cell.Rune = ' '
							cell.Grapheme = " "
							cell.Width = 1
							cell.Continuation = false
							grid.Cells[row][c] = cell
						}
						lastLeadCol = -1
					}
					i = j + 1
					continue
				}
			} else if next == ']' {
				// OSC sequence: skip until BEL (0x07) or ST (ESC \)
				j := i + 2
				for j < n {
					if input[j] == 0x07 {
						j++
						break
					}
					if input[j] == 0x1b && j+1 < n && input[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				i = j
				continue
			}
		}

		// Segment up to the next control/escape byte so SGR transitions stay outside grapheme text.
		segEnd := i
		for segEnd < n {
			c := input[segEnd]
			if c == 0x1b || c == '\r' || c == '\n' || c == '\t' {
				break
			}
			segEnd++
		}
		if segEnd == i {
			i++
			continue
		}
		seg := input[i:segEnd]
		i = segEnd

		for len(seg) > 0 && row < grid.Rows {
			r0, r0Size := utf8.DecodeRuneInString(seg)
			if r0 < 0x20 || r0 == 0x7f {
				seg = seg[r0Size:]
				continue
			}
			// If a combining mark, variation selector, or ZWJ arrives immediately after an
			// escape sequence, attach it to the previous leading cell on this row without
			// advancing the column.
			if IsAttachingRune(r0) && lastLeadCol >= 0 && lastLeadCol < grid.Cols {
				prev := &grid.Cells[row][lastLeadCol]
				if r0 == 0x200D {
					// Attach ZWJ plus any immediately following rune/extensions.
					cluster, _, _ := NextGrapheme(prev.Grapheme + seg)
					extraLen := len(cluster) - len(prev.Grapheme)
					if extraLen > 0 && extraLen <= len(seg) {
						prev.Grapheme = cluster
						seg = seg[extraLen:]
					} else {
						prev.Grapheme += seg[:r0Size]
						seg = seg[r0Size:]
					}
				} else {
					prev.Grapheme += seg[:r0Size]
					seg = seg[r0Size:]
				}
				newW := GraphemeWidth(prev.Grapheme)
				if newW == 2 && prev.Width == 1 && lastLeadCol+1 < grid.Cols {
					prev.Width = 2
					cont := *prev
					cont.Rune = 0
					cont.Grapheme = ""
					cont.Width = 0
					cont.Continuation = true
					grid.Cells[row][lastLeadCol+1] = cont
					if col == lastLeadCol+1 {
						col = lastLeadCol + 2
					}
				}
				continue
			}

			cluster, cellW, byteLen := NextGrapheme(seg)
			seg = seg[byteLen:]
			if cellW == 0 {
				// Standalone zero-width rune with no preceding cell: ignore without advancing.
				continue
			}
			if col >= grid.Cols {
				continue
			}
			if cellW == 2 {
				if col+1 >= grid.Cols {
					// Wide grapheme cannot fit in the final single column; stop advancing this row.
					col = grid.Cols
					continue
				}
				lead := curStyle
				lead.Rune = r0
				lead.Grapheme = cluster
				lead.Width = 2
				lead.Continuation = false
				grid.Cells[row][col] = lead

				cont := curStyle
				cont.Rune = 0
				cont.Grapheme = ""
				cont.Width = 0
				cont.Continuation = true
				grid.Cells[row][col+1] = cont

				lastLeadCol = col
				col += 2
				continue
			}

			cell := curStyle
			cell.Rune = r0
			cell.Grapheme = cluster
			cell.Width = 1
			cell.Continuation = false
			grid.Cells[row][col] = cell
			lastLeadCol = col
			col++
		}
	}

	return grid
}

// StripANSI removes ANSI CSI and OSC escape sequences from input, preserving plain text.
func StripANSI(input string) string {
	var sb strings.Builder
	sb.Grow(len(input))
	n := len(input)
	for i := 0; i < n; {
		if input[i] == 0x1b && i+1 < n {
			next := input[i+1]
			if next == '[' {
				j := i + 2
				for j < n && (input[j] < 0x40 || input[j] > 0x7E) {
					j++
				}
				if j < n {
					i = j + 1
					continue
				}
			} else if next == ']' {
				j := i + 2
				for j < n {
					if input[j] == 0x07 {
						j++
						break
					}
					if input[j] == 0x1b && j+1 < n && input[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				i = j
				continue
			}
		}
		sb.WriteByte(input[i])
		i++
	}
	return sb.String()
}

func applySGR(style *Cell, paramStr string, theme Theme) {
	if paramStr == "" {
		resetStyle(style, theme)
		return
	}

	// Normalize colon subparameters (e.g. 38:2:r:g:b) into semicolons for uniform parsing,
	// while handling optional colorspace parameter in 38:2::r:g:b.
	normalized := strings.ReplaceAll(paramStr, ":", ";")
	tokens := strings.Split(normalized, ";")
	nums := make([]int, 0, len(tokens))
	for _, tok := range tokens {
		if tok == "" {
			nums = append(nums, 0)
			continue
		}
		v, err := strconv.Atoi(tok)
		if err != nil {
			continue
		}
		nums = append(nums, v)
	}

	for idx := 0; idx < len(nums); idx++ {
		code := nums[idx]
		switch {
		case code == 0:
			resetStyle(style, theme)
		case code == 1:
			style.Bold = true
		case code == 2:
			style.Dim = true
		case code == 3:
			style.Italic = true
		case code == 4:
			style.Underline = true
		case code == 7:
			style.Inverse = true
		case code == 22:
			style.Bold = false
			style.Dim = false
		case code == 23:
			style.Italic = false
		case code == 24:
			style.Underline = false
		case code == 27:
			style.Inverse = false
		case code >= 30 && code <= 37:
			style.FG = theme.Palette16[code-30]
		case code == 39:
			style.FG = theme.DefaultFG
		case code >= 40 && code <= 47:
			style.BG = theme.Palette16[code-40]
		case code == 49:
			style.BG = theme.DefaultBG
		case code >= 90 && code <= 97:
			style.FG = theme.Palette16[8+(code-90)]
		case code >= 100 && code <= 107:
			style.BG = theme.Palette16[8+(code-100)]
		case code == 38 || code == 48:
			isFG := code == 38
			if idx+1 >= len(nums) {
				continue
			}
			mode := nums[idx+1]
			if mode == 5 && idx+2 < len(nums) {
				c256 := Color256(nums[idx+2], theme)
				if isFG {
					style.FG = c256
				} else {
					style.BG = c256
				}
				idx += 2
			} else if mode == 2 && idx+4 < len(nums) {
				r := clampByte(nums[idx+2])
				g := clampByte(nums[idx+3])
				b := clampByte(nums[idx+4])
				rgb := color.RGBA{R: r, G: g, B: b, A: 0xFF}
				if isFG {
					style.FG = rgb
				} else {
					style.BG = rgb
				}
				idx += 4
			}
		}
	}
}

func resetStyle(style *Cell, theme Theme) {
	style.FG = theme.DefaultFG
	style.BG = theme.DefaultBG
	style.Bold = false
	style.Dim = false
	style.Italic = false
	style.Underline = false
	style.Inverse = false
}

// Color256 converts an xterm 256-color index (0..255) to an RGBA color.
func Color256(index int, theme Theme) color.RGBA {
	if index < 0 {
		index = 0
	}
	if index < 16 {
		return theme.Palette16[index]
	}
	if index < 232 {
		n := index - 16
		rIdx := n / 36
		gIdx := (n % 36) / 6
		bIdx := n % 6
		cubeVal := func(v int) uint8 {
			if v == 0 {
				return 0
			}
			return uint8(55 + v*40)
		}
		return color.RGBA{
			R: cubeVal(rIdx),
			G: cubeVal(gIdx),
			B: cubeVal(bIdx),
			A: 0xFF,
		}
	}
	if index <= 255 {
		gray := uint8(8 + (index-232)*10)
		return color.RGBA{R: gray, G: gray, B: gray, A: 0xFF}
	}
	return theme.DefaultFG
}

func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// StyleSpan represents a contiguous horizontal run of cells on a single row
// that share non-default foreground, background, or text style attributes.
type StyleSpan struct {
	Row       int    `json:"row"`
	StartCol  int    `json:"start_col"`
	EndCol    int    `json:"end_col"`
	Text      string `json:"text"`
	FG        string `json:"fg,omitempty"`
	BG        string `json:"bg,omitempty"`
	Bold      bool   `json:"bold,omitempty"`
	Dim       bool   `json:"dim,omitempty"`
	Italic    bool   `json:"italic,omitempty"`
	Underline bool   `json:"underline,omitempty"`
	Inverse   bool   `json:"inverse,omitempty"`
}

// ExtractStyleSpans parses ANSI terminal output into a CellGrid and returns compact horizontal
// spans for all cells that have non-default colors or text attributes.
func ExtractStyleSpans(input string, cols, rows int, theme Theme) []StyleSpan {
	lines := strings.Split(input, "\n")
	if len(lines) > rows {
		rows = len(lines)
	}
	grid := ParseANSI(input, cols, rows, theme)
	var spans []StyleSpan

	for r := 0; r < grid.Rows; r++ {
		rowCells := grid.Cells[r]
		c := 0
		for c < grid.Cols {
			cell := rowCells[c]
			if !hasNonDefaultStyle(cell, theme) {
				c++
				continue
			}
			startCol := c
			for c < grid.Cols && sameStyle(rowCells[c], cell) {
				c++
			}
			endCol := c - 1
			if cell.BG == theme.DefaultBG && !cell.Inverse {
				for endCol >= startCol && !rowCells[endCol].Continuation && rowCells[endCol].Text() == " " {
					endCol--
				}
				if endCol < startCol {
					continue
				}
			}
			var sb strings.Builder
			for k := startCol; k <= endCol; k++ {
				if rowCells[k].Continuation {
					continue
				}
				sb.WriteString(rowCells[k].Text())
			}
			text := sb.String()
			span := StyleSpan{
				Row:       r,
				StartCol:  startCol,
				EndCol:    endCol,
				Text:      text,
				Bold:      cell.Bold,
				Dim:       cell.Dim,
				Italic:    cell.Italic,
				Underline: cell.Underline,
				Inverse:   cell.Inverse,
			}
			if cell.FG != theme.DefaultFG {
				span.FG = formatHexColor(cell.FG)
			}
			if cell.BG != theme.DefaultBG {
				span.BG = formatHexColor(cell.BG)
			}
			spans = append(spans, span)
		}
	}
	return spans
}

func hasNonDefaultStyle(c Cell, theme Theme) bool {
	return c.FG != theme.DefaultFG ||
		c.BG != theme.DefaultBG ||
		c.Bold || c.Dim || c.Italic || c.Underline || c.Inverse
}

func sameStyle(a, b Cell) bool {
	return a.FG == b.FG &&
		a.BG == b.BG &&
		a.Bold == b.Bold &&
		a.Dim == b.Dim &&
		a.Italic == b.Italic &&
		a.Underline == b.Underline &&
		a.Inverse == b.Inverse
}

func formatHexColor(c color.RGBA) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}
