package render

import (
	"math"
	"strings"
	"testing"
)

func TestUnicodeCellGridPositions(t *testing.T) {
	theme := DraculaTheme()

	t.Run("CJK wide character A界B", func(t *testing.T) {
		grid := ParseANSI("A界B", 10, 2, theme)
		if got := grid.Cells[0][0]; got.Text() != "A" || got.CellWidth() != 1 || got.Continuation {
			t.Fatalf("col 0 = %+v, want A width 1", got)
		}
		if got := grid.Cells[0][1]; got.Text() != "界" || got.CellWidth() != 2 || got.Continuation {
			t.Fatalf("col 1 = %+v, want 界 width 2", got)
		}
		if got := grid.Cells[0][2]; !got.Continuation || got.CellWidth() != 0 || got.Text() != "" {
			t.Fatalf("col 2 = %+v, want continuation cell", got)
		}
		if got := grid.Cells[0][3]; got.Text() != "B" || got.CellWidth() != 1 || got.Continuation {
			t.Fatalf("col 3 = %+v, want B width 1", got)
		}
	})

	t.Run("decomposed combining accent Ae\\u0301B", func(t *testing.T) {
		grid := ParseANSI("Ae\u0301B", 10, 2, theme)
		if got := grid.Cells[0][0]; got.Text() != "A" || got.CellWidth() != 1 {
			t.Fatalf("col 0 = %+v, want A", got)
		}
		if got := grid.Cells[0][1]; got.Text() != "e\u0301" || got.CellWidth() != 1 {
			t.Fatalf("col 1 = %+v, want e+combining acute width 1", got)
		}
		if got := grid.Cells[0][2]; got.Text() != "B" || got.CellWidth() != 1 {
			t.Fatalf("col 2 = %+v, want B at col 2", got)
		}
	})

	t.Run("variation selectors and ZWJ emoji", func(t *testing.T) {
		// VS16 upgrades U+2764 (heart) to 2 cells; VS15 keeps it at 1 cell.
		grid := ParseANSI("\u2764\uFE0FX\u2764\uFE0EY", 12, 2, theme)
		if grid.Cells[0][0].CellWidth() != 2 || !grid.Cells[0][1].Continuation {
			t.Fatalf("VS16 heart should occupy 2 cells: col0=%+v col1=%+v", grid.Cells[0][0], grid.Cells[0][1])
		}
		if grid.Cells[0][2].Text() != "X" {
			t.Fatalf("col 2 = %q, want X", grid.Cells[0][2].Text())
		}
		if grid.Cells[0][3].CellWidth() != 1 {
			t.Fatalf("VS15 heart should occupy 1 cell: %+v", grid.Cells[0][3])
		}
		if grid.Cells[0][4].Text() != "Y" {
			t.Fatalf("col 4 = %q, want Y", grid.Cells[0][4].Text())
		}

		// ZWJ family emoji occupies 2 cells total, followed by Z at col 2.
		zwj := "👨\u200d👩\u200d👧\u200d👦Z"
		gridZWJ := ParseANSI(zwj, 10, 2, theme)
		if gridZWJ.Cells[0][0].CellWidth() != 2 || !gridZWJ.Cells[0][1].Continuation {
			t.Fatalf("ZWJ emoji should occupy 2 cells: col0=%+v col1=%+v", gridZWJ.Cells[0][0], gridZWJ.Cells[0][1])
		}
		if gridZWJ.Cells[0][2].Text() != "Z" {
			t.Fatalf("col 2 after ZWJ emoji = %q, want Z", gridZWJ.Cells[0][2].Text())
		}
	})

	t.Run("styled boundaries around wide and combining cells", func(t *testing.T) {
		ansi := "A\x1b[31m界\x1b[0mB"
		spans := ExtractStyleSpans(ansi, 10, 2, theme)
		if len(spans) != 1 {
			t.Fatalf("expected 1 style span, got %d: %+v", len(spans), spans)
		}
		if spans[0].StartCol != 1 || spans[0].EndCol != 2 || spans[0].Text != "界" {
			t.Fatalf("wide style span = %+v, want StartCol=1 EndCol=2 Text=界", spans[0])
		}

		// Combining mark after SGR change attaches to previous cell without advancing column.
		ansiComb := "\x1b[32me\x1b[0m\u0301X"
		grid := ParseANSI(ansiComb, 10, 2, theme)
		if grid.Cells[0][0].Text() != "e\u0301" || grid.Cells[0][1].Text() != "X" {
			t.Fatalf("combining mark across SGR failed: col0=%q col1=%q", grid.Cells[0][0].Text(), grid.Cells[0][1].Text())
		}
	})
}

func TestWideGlyphMaskCropAndCursorOverlay(t *testing.T) {
	p := GetFontPipeline("", 14.0)
	wideMask, _ := p.ResolveGraphemeGlyph("界", 2, false, false)
	if wideMask.Bounds().Dx() != 2*p.CellWidth || wideMask.Bounds().Dy() != p.CellHeight {
		t.Fatalf("wide glyph mask bounds = %v, want %dx%d", wideMask.Bounds(), 2*p.CellWidth, p.CellHeight)
	}
	combMask, _ := p.ResolveGraphemeGlyph("e\u0301", 1, false, false)
	if combMask.Bounds().Dx() != p.CellWidth {
		t.Fatalf("combining glyph mask width = %d, want %d", combMask.Bounds().Dx(), p.CellWidth)
	}

	// Crop starting on the continuation cell (col 2 of "A界B") must keep B at sub-col 1 (pane col 3).
	img, err := RasterizeChecked(RasterOptions{
		ANSI:          "A界B",
		Cols:          6,
		Rows:          2,
		Region:        &CropRegion{Col: 2, Row: 0, Width: 3, Height: 1},
		FontSize:      14.0,
		ShowCursor:    true,
		CursorX:       3,
		CursorY:       0,
		CursorVisible: true,
	})
	if err != nil {
		t.Fatalf("RasterizeChecked crop through wide glyph failed: %v", err)
	}
	if img.Bounds().Dx() != 3*p.CellWidth || img.Bounds().Dy() != p.CellHeight {
		t.Fatalf("cropped image bounds = %v, want %dx%d", img.Bounds(), 3*p.CellWidth, p.CellHeight)
	}
	// Cursor is at pane col 3 => sub-col 1; verify cursor BG color is present in sub-col 1.
	theme := DraculaTheme()
	curPx := img.RGBAAt(p.CellWidth+p.CellWidth-1, p.CellHeight-1)
	if curPx != theme.CursorBG {
		t.Fatalf("expected cursor BG %v at sub-col 1 (pane col 3), got %v", theme.CursorBG, curPx)
	}
}

func TestValidateRasterOptionsBoundsAndOverflow(t *testing.T) {
	valid := RasterOptions{Cols: 80, Rows: 24, FontSize: 14, Scale: 1}
	if err := ValidateRasterOptions(valid); err != nil {
		t.Fatalf("valid options rejected: %v", err)
	}
	// Boundary values: scale [0.25, 4], font size [6, 48].
	for _, tc := range []RasterOptions{
		{Cols: 80, Rows: 24, FontSize: 6, Scale: 0.25},
		{Cols: 20, Rows: 10, FontSize: 48, Scale: 4.0},
	} {
		if err := ValidateRasterOptions(tc); err != nil {
			t.Fatalf("boundary options %+v rejected: %v", tc, err)
		}
	}

	// Invalid cases: non-finite, out-of-range, out-of-viewport crop, >16M pixels.
	badCases := []struct {
		name  string
		opts  RasterOptions
		field string
	}{
		{"nan-scale", RasterOptions{Cols: 80, Rows: 24, Scale: math.NaN()}, "scale"},
		{"inf-scale", RasterOptions{Cols: 80, Rows: 24, Scale: math.Inf(1)}, "scale"},
		{"small-scale", RasterOptions{Cols: 80, Rows: 24, Scale: 0.24}, "scale"},
		{"large-scale", RasterOptions{Cols: 80, Rows: 24, Scale: 4.01}, "scale"},
		{"nan-font", RasterOptions{Cols: 80, Rows: 24, FontSize: math.NaN()}, "font_size"},
		{"small-font", RasterOptions{Cols: 80, Rows: 24, FontSize: 5.9}, "font_size"},
		{"large-font", RasterOptions{Cols: 80, Rows: 24, FontSize: 48.1}, "font_size"},
		{"zero-cols", RasterOptions{Cols: 0, Rows: 24}, "viewport"},
		{"huge-cols", RasterOptions{Cols: 5000, Rows: 24}, "viewport"},
		{"crop-outside-x", RasterOptions{Cols: 80, Rows: 24, Region: &CropRegion{Col: 75, Row: 0, Width: 10, Height: 5}}, "region"},
		{"crop-outside-y", RasterOptions{Cols: 80, Rows: 24, Region: &CropRegion{Col: 0, Row: 20, Width: 10, Height: 5}}, "region"},
		{"exceeds-16m-source", RasterOptions{Cols: 1000, Rows: 1000, FontSize: 14, Scale: 0.25}, "screenshot"},
		{"exceeds-16m-scaled", RasterOptions{Cols: 300, Rows: 100, FontSize: 20, Scale: 4.0}, "screenshot"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRasterOptions(tc.opts)
			if err == nil {
				t.Fatalf("expected error for %s (%+v)", tc.name, tc.opts)
			}
			if !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("error %q does not mention field %q", err.Error(), tc.field)
			}
			if _, pngErr := RenderPNG(tc.opts); pngErr == nil {
				t.Fatalf("RenderPNG did not reject %s", tc.name)
			}
		})
	}
}
