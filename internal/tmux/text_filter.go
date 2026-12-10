package tmux

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/amagyar/taimux/internal/render"
)

// DisplayWidth returns the terminal cell width of s using the same grapheme-cluster
// width rules used by screenshot rasterization.
func DisplayWidth(s string) int {
	width := 0
	for len(s) > 0 {
		_, w, n := render.NextGrapheme(s)
		if n <= 0 {
			break
		}
		width += w
		s = s[n:]
	}
	return width
}

// ValidateTextRegion parses and validates a 0-based "col,row,w,h" viewport text region
// against session dimensions, rejecting combination with scrollback > 0.
func ValidateTextRegion(region string, cols, rows, scrollback int) (*render.CropRegion, error) {
	if strings.TrimSpace(region) == "" {
		return nil, nil
	}
	if scrollback > 0 {
		return nil, fmt.Errorf("region cannot be combined with scrollback")
	}
	crop, err := render.ParseCropRegion(region)
	if err != nil {
		return nil, err
	}
	if crop == nil {
		return nil, nil
	}
	if cols > 0 && rows > 0 {
		if crop.Col < 0 || crop.Row < 0 || crop.Col+crop.Width > cols || crop.Row+crop.Height > rows {
			return nil, fmt.Errorf("region %d,%d,%d,%d exceeds %dx%d viewport bounds",
				crop.Col, crop.Row, crop.Width, crop.Height, cols, rows)
		}
	}
	return crop, nil
}

// CropTextRegion crops viewport text to the 0-based rectangular cell region (Col, Row, Width, Height),
// slicing each selected row by terminal display cell width.
func CropTextRegion(text string, reg *render.CropRegion) string {
	if reg == nil {
		return text
	}
	lines := strings.Split(text, "\n")
	if reg.Row >= len(lines) {
		return ""
	}
	endRow := reg.Row + reg.Height
	if endRow > len(lines) {
		endRow = len(lines)
	}
	out := make([]string, 0, endRow-reg.Row)
	startCol := reg.Col
	endCol := reg.Col + reg.Width
	for r := reg.Row; r < endRow; r++ {
		out = append(out, sliceLineByCells(lines[r], startCol, endCol))
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

func sliceLineByCells(line string, startCol, endCol int) string {
	var b strings.Builder
	col := 0
	s := line
	for len(s) > 0 && col < endCol {
		cluster, w, n := render.NextGrapheme(s)
		if n <= 0 {
			break
		}
		if col >= startCol && col+w <= endCol {
			b.WriteString(cluster)
		}
		col += w
		s = s[n:]
	}
	return strings.TrimRight(b.String(), " \t")
}

// TrimBorderAndBlankLines removes blank lines and lines composed exclusively of
// whitespace and box-drawing, block-element, or ASCII border/separator characters.
func TrimBorderAndBlankLines(text string) string {
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if isBlankOrBorderLine(line) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func isBlankOrBorderLine(line string) bool {
	for _, r := range line {
		if unicode.IsSpace(r) {
			continue
		}
		if isBorderRune(r) {
			continue
		}
		return false
	}
	return true
}

func isBorderRune(r rune) bool {
	// Unicode Box Drawing (U+2500..U+257F) and Block Elements (U+2580..U+259F).
	if r >= 0x2500 && r <= 0x259F {
		return true
	}
	switch r {
	case '-', '=', '+', '|', '_':
		return true
	}
	return false
}
