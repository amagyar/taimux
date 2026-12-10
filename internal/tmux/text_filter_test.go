package tmux

import (
	"strings"
	"testing"

	"github.com/amagyar/taimux/internal/render"
)

func TestCropTextRegionASCIIAndWideUnicode(t *testing.T) {
	screen := strings.Join([]string{
		"MAIN_HEADER         | SIDE_PANEL",
		"Hello 世界 ok       | SIDE_ROW_1",
		"Line 2 content      | SIDE_ROW_2",
		"Footer line         | SIDE_ROW_3",
	}, "\n")

	// Crop columns 0..19 (exclude right side panel starting at col 20), rows 0..2.
	cropped := CropTextRegion(screen, &render.CropRegion{Col: 0, Row: 0, Width: 20, Height: 3})
	lines := strings.Split(cropped, "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 cropped rows, got %d: %q", len(lines), cropped)
	}
	if lines[0] != "MAIN_HEADER" || lines[1] != "Hello 世界 ok" || lines[2] != "Line 2 content" {
		t.Fatalf("unexpected cropped rows: %#v", lines)
	}
	if strings.Contains(cropped, "SIDE_PANEL") || strings.Contains(cropped, "SIDE_ROW") {
		t.Fatalf("expected side panel to be excluded, got:\n%s", cropped)
	}

	// Slice starting inside a wide-character row: "Hello " is 6 cells, "世" is cols 6..7, "界" is cols 8..9, " ok" is 10..12.
	sub := CropTextRegion(screen, &render.CropRegion{Col: 6, Row: 1, Width: 7, Height: 1})
	if sub != "世界 ok" {
		t.Fatalf("expected wide-char slice %q, got %q", "世界 ok", sub)
	}
}

func TestTrimBorderAndBlankLines(t *testing.T) {
	raw := strings.Join([]string{
		"",
		"┌──────────────────┐",
		"│                  │",
		"│  Hello from TUI  │",
		"├──────────────────┤",
		"   ",
		"+------------------+",
		"====================",
		"  Actual content   ",
		"└──────────────────┘",
		"",
	}, "\n")

	got := TrimBorderAndBlankLines(raw)
	want := "│  Hello from TUI  │\n  Actual content   "
	if got != want {
		t.Fatalf("TrimBorderAndBlankLines mismatch:\ngot:\n%q\nwant:\n%q", got, want)
	}
}

func TestValidateTextRegion(t *testing.T) {
	if reg, err := ValidateTextRegion("0,0,80,24", 120, 36, 0); err != nil || reg == nil || reg.Width != 80 {
		t.Fatalf("expected valid region, got reg=%+v err=%v", reg, err)
	}
	if _, err := ValidateTextRegion("100,0,40,10", 120, 36, 0); err == nil {
		t.Fatalf("expected out-of-bounds region to fail")
	}
	if _, err := ValidateTextRegion("0,0,80,24", 120, 36, 50); err == nil {
		t.Fatalf("expected region + scrollback to fail")
	}
}
