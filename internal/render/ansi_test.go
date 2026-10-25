package render

import (
	"image/color"
	"testing"
)

func TestParseANSIStylesAndColors(t *testing.T) {
	theme := DraculaTheme()

	// Line 0: 16-color bold + underline ("Hi")
	// Line 1: 256-color fg (index 196) + bg (index 235) ("Box")
	// Line 2: 24-bit TrueColor fg (10,20,30) + bg (200,210,220) + inverse ("TC")
	input := "\x1b[1;4;31;44mHi\x1b[0m\n" +
		"\x1b[38;5;196;48;5;235mBox\x1b[m\n" +
		"\x1b[38;2;10;20;30;48;2;200;210;220;7mTC\x1b[27m"

	grid := ParseANSI(input, 20, 5, theme)

	// Check Line 0 ('H')
	c0 := grid.Cells[0][0]
	if c0.Rune != 'H' || !c0.Bold || !c0.Underline {
		t.Fatalf("unexpected Line 0 cell 0: %+v", c0)
	}
	if c0.FG != theme.Palette16[1] || c0.BG != theme.Palette16[4] {
		t.Fatalf("unexpected 16-color FG/BG: fg=%+v bg=%+v", c0.FG, c0.BG)
	}

	// Check reset after "Hi"
	cReset := grid.Cells[0][2]
	if cReset.FG != theme.DefaultFG || cReset.BG != theme.DefaultBG || cReset.Bold {
		t.Fatalf("expected style reset at (0,2), got %+v", cReset)
	}

	// Check Line 1 ('B' with 256-color)
	c1 := grid.Cells[1][0]
	wantFG256 := Color256(196, theme)
	wantBG256 := Color256(235, theme)
	if c1.Rune != 'B' || c1.FG != wantFG256 || c1.BG != wantBG256 {
		t.Fatalf("unexpected 256-color cell: %+v (want fg=%+v bg=%+v)", c1, wantFG256, wantBG256)
	}

	// Check Line 2 ('T' with TrueColor + Inverse)
	c2 := grid.Cells[2][0]
	wantTCFG := color.RGBA{R: 10, G: 20, B: 30, A: 255}
	wantTCBG := color.RGBA{R: 200, G: 210, B: 220, A: 255}
	if c2.Rune != 'T' || c2.FG != wantTCFG || c2.BG != wantTCBG || !c2.Inverse {
		t.Fatalf("unexpected TrueColor cell: %+v", c2)
	}
	effFG, effBG := c2.EffectiveColors()
	if effFG != wantTCBG || effBG != wantTCFG {
		t.Fatalf("expected Inverse to swap effective colors, got fg=%+v bg=%+v", effFG, effBG)
	}
}

func TestResolveThemePalettes(t *testing.T) {
	if got := ResolveTheme("monokai"); got.Name != "monokai" || got.DefaultBG == DraculaTheme().DefaultBG {
		t.Fatalf("expected monokai theme, got %+v", got)
	}
	if got := ResolveTheme("light"); got.Name != "light" || got.DefaultBG != (color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}) {
		t.Fatalf("expected light theme with white background, got %+v", got)
	}
	if got := ResolveTheme("unknown"); got.Name != "dracula" {
		t.Fatalf("expected default dracula theme for unknown name, got %+v", got)
	}
}

func TestExtractStyleSpans(t *testing.T) {
	theme := DraculaTheme()
	input := "plain text\n" +
		"  \x1b[1;31mERROR:\x1b[0m failed\n" +
		"\x1b[7m> Selected Row\x1b[27m"

	spans := ExtractStyleSpans(input, 40, 4, theme)
	if len(spans) != 2 {
		t.Fatalf("expected 2 non-default style spans, got %d: %+v", len(spans), spans)
	}

	if spans[0].Row != 1 || spans[0].StartCol != 2 || spans[0].EndCol != 7 || spans[0].Text != "ERROR:" || !spans[0].Bold || spans[0].FG != "#ff5555" {
		t.Fatalf("unexpected span[0]: %+v", spans[0])
	}
	if spans[1].Row != 2 || spans[1].StartCol != 0 || spans[1].Text != "> Selected Row" || !spans[1].Inverse {
		t.Fatalf("unexpected span[1]: %+v", spans[1])
	}
}
