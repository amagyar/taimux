package render

import (
	"testing"
)

func FuzzParseANSI(f *testing.F) {
	f.Add("hello world\n", 80, 24)
	f.Add("\x1b[31;1mred bold\x1b[0m\x1b]0;title\x07\x1b]52;c;YWJj\x1b\\", 40, 12)
	f.Add("\x1b[38;5;196m\x1b[48;2;1;2;3memoji 🚀 漢字\x1b[2J\x1b[H", 20, 5)
	f.Add("\x1b[999999;999999H\x1b[?25l\x1b[9999D", 10, 4)
	f.Add("\x1b[", 80, 24)
	f.Add("\x1b]", 80, 24)

	theme := DraculaTheme()
	f.Fuzz(func(t *testing.T, input string, cols, rows int) {
		if cols < 1 {
			cols = 1
		} else if cols > 200 {
			cols = 200
		}
		if rows < 1 {
			rows = 1
		} else if rows > 100 {
			rows = 100
		}
		grid := ParseANSI(input, cols, rows, theme)
		if grid == nil {
			t.Fatal("ParseANSI returned nil grid")
		}
		if grid.Cols != cols || grid.Rows != rows {
			t.Fatalf("unexpected grid dimensions: got %dx%d, want %dx%d", grid.Cols, grid.Rows, cols, rows)
		}
		_ = ExtractStyleSpans(input, cols, rows, theme)
	})
}

func FuzzStripANSI(f *testing.F) {
	f.Add("plain text")
	f.Add("\x1b[32mok\x1b[0m")
	f.Add("\x1b]8;;https://example.com\x07link\x1b]8;;\x07")
	f.Add("\x1bP+q544e\x1b\\tail")
	f.Add("\x1b[")

	f.Fuzz(func(t *testing.T, input string) {
		_ = StripANSI(input)
	})
}
