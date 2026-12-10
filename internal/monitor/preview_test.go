package monitor

import (
	"strings"
	"testing"

	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestRenderPreviewLinesPreservesSGRAndCropsWideChars(t *testing.T) {
	capRes := &tmux.CaptureResult{
		Cols:    20,
		Rows:    4,
		ANSI:    "\x1b[32mhello\x1b[0m 世界\nsecond line\nthird line\nfourth line",
	}

	lines, vp := RenderPreviewLines(capRes, 10, 2, 0, 0)
	if !vp.Clipped || vp.Cols != 20 || vp.Rows != 4 || vp.VisibleCols != 10 || vp.VisibleRows != 2 {
		t.Fatalf("unexpected viewport: %+v", vp)
	}
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
	// Colored "hello" should retain SGR truecolor sequence.
	if !strings.Contains(lines[0], "\x1b[0;38;2;") {
		t.Fatalf("expected safe SGR color in line 0, got %q", lines[0])
	}
	plain0 := render.StripANSI(lines[0])
	if !strings.Contains(plain0, "hello") {
		t.Fatalf("expected 'hello' in stripped line 0, got %q", plain0)
	}

	// Panning down reveals third/fourth lines.
	panned, vp2 := RenderPreviewLines(capRes, 10, 2, 0, 2)
	if vp2.PanRow != 2 {
		t.Fatalf("expected PanRow=2, got %d", vp2.PanRow)
	}
	if !strings.HasPrefix(render.StripANSI(panned[0]), "third line") {
		t.Fatalf("expected 'third line', got %q", render.StripANSI(panned[0]))
	}
}

func TestRenderPreviewLinesBlocksUntrustedEscapes(t *testing.T) {
	// Include OSC 52 clipboard write, OSC 8 hyperlink, OSC 0 title hijack, and CSI cursor move.
	malicious := "\x1b]52;c;cHduZWQ=\x07\x1b]0;PWNED\x07\x1b]8;;https://evil.example\x07click\x1b]8;;\x07 \x1b[2J\x1b[10;10Hsafe"
	capRes := &tmux.CaptureResult{
		Cols:    40,
		Rows:    2,
		ANSI:    malicious,
	}

	lines, _ := RenderPreviewLines(capRes, 40, 2, 0, 0)
	joined := strings.Join(lines, "\n")

	if strings.Contains(joined, "\x1b]") {
		t.Fatalf("OSC sequence leaked into rendered preview: %q", joined)
	}
	if strings.Contains(joined, "\x07") {
		t.Fatalf("BEL leaked into rendered preview: %q", joined)
	}
	if strings.Contains(joined, "\x1b[2J") || strings.Contains(joined, "\x1b[10;10H") {
		t.Fatalf("unsafe CSI sequence leaked into rendered preview: %q", joined)
	}
	if strings.Contains(joined, "PWNED") || strings.Contains(joined, "cHduZWQ=") {
		t.Fatalf("OSC payload leaked into rendered preview: %q", joined)
	}
	if !strings.Contains(render.StripANSI(joined), "safe") {
		t.Fatalf("expected benign text 'safe' to remain, got %q", render.StripANSI(joined))
	}
}
