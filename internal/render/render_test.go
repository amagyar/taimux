package render

import (
	"encoding/json"
	"image"
	"testing"
)

func countNonZeroAlpha(mask *image.Alpha) int {
	b := mask.Bounds()
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if mask.AlphaAt(x, y).A > 0 {
				count++
			}
		}
	}
	return count
}

func TestProceduralPrimitivesSeamlessBounds(t *testing.T) {
	w, h := 10, 20

	// 1. Horizontal box line '─' (U+2500) must touch both left (x=0) and right (x=w-1) edges
	hLine := RenderProceduralPrimitive('─', w, h)
	leftTouched, rightTouched := false, false
	for y := 0; y < h; y++ {
		if hLine.AlphaAt(0, y).A > 0 {
			leftTouched = true
		}
		if hLine.AlphaAt(w-1, y).A > 0 {
			rightTouched = true
		}
	}
	if !leftTouched || !rightTouched {
		t.Fatalf("expected '─' to touch both horizontal cell edges (left=%v, right=%v)", leftTouched, rightTouched)
	}

	// 2. Vertical box line '│' (U+2502) must touch both top (y=0) and bottom (y=h-1) edges
	vLine := RenderProceduralPrimitive('│', w, h)
	topTouched, bottomTouched := false, false
	for x := 0; x < w; x++ {
		if vLine.AlphaAt(x, 0).A > 0 {
			topTouched = true
		}
		if vLine.AlphaAt(x, h-1).A > 0 {
			bottomTouched = true
		}
	}
	if !topTouched || !bottomTouched {
		t.Fatalf("expected '│' to touch both vertical cell edges (top=%v, bottom=%v)", topTouched, bottomTouched)
	}

	// 3. Full block '█' (U+2588), Braille '⠋' (U+280B), and Powerline '\ue0b0' must have non-zero coverage
	for _, r := range []rune{'█', '▀', '▄', '░', '⠋', '\ue0b0', '\ue0b2'} {
		if !IsProceduralPrimitive(r) {
			t.Fatalf("expected %U to be recognized as procedural primitive", r)
		}
		m := RenderProceduralPrimitive(r, w, h)
		if countNonZeroAlpha(m) == 0 {
			t.Fatalf("expected non-empty alpha mask for procedural rune %U", r)
		}
	}
}

func TestFourStageFontPipelineAndGlyphCache(t *testing.T) {
	p := NewFontPipeline("", 14.0)

	// Stage 1: Procedural box/powerline
	mask1, stage1 := p.ResolveGlyph('┌', false)
	if stage1 != StageProcedural || countNonZeroAlpha(mask1) == 0 {
		t.Fatalf("expected StageProcedural for '┌', got stage=%d pixels=%d", stage1, countNonZeroAlpha(mask1))
	}

	// Stage 2 or 3: Standard ASCII character 'A'
	maskA, stageA := p.ResolveGlyph('A', false)
	if (stageA != StageLocalFont && stageA != StageEmbedded) || countNonZeroAlpha(maskA) == 0 {
		t.Fatalf("expected StageLocalFont or StageEmbedded for 'A', got stage=%d pixels=%d", stageA, countNonZeroAlpha(maskA))
	}

	// Verify glyph cache returns identical pointer on second lookup
	maskACached, _ := p.ResolveGlyph('A', false)
	if maskA != maskACached {
		t.Fatalf("expected second ResolveGlyph('A') call to hit bitmap cache")
	}

	// Headless fallback test: simulate no local font installed and verify Nerd Font PUA icons still render
	headlessPipeline := &FontPipeline{
		CellWidth:    p.CellWidth,
		CellHeight:   p.CellHeight,
		Baseline:     p.Baseline,
		localFont:    nil,
		embeddedFont: p.embeddedFont,
		osFont:       nil,
		cache:        make(map[glyphCacheKey]cachedGlyph),
	}
	for _, icon := range []rune{0xF07B /* folder */, 0xE0A0 /* git branch */, 0xF15B /* file */} {
		m, st := headlessPipeline.ResolveGlyph(icon, false)
		if st != StageEmbedded || countNonZeroAlpha(m) == 0 {
			t.Fatalf("expected headless Nerd Font icon %U to render via StageEmbedded, got stage=%d pixels=%d", icon, st, countNonZeroAlpha(m))
		}
	}

	// Verify Italic styling produces a distinct sheared glyph mask
	// Pin the font so local font discovery cannot change this assertion.
	maskReg, _ := headlessPipeline.ResolveStyledGlyph('I', false, false)
	maskItal, _ := headlessPipeline.ResolveStyledGlyph('I', false, true)
	if maskReg == maskItal {
		t.Fatalf("expected italic glyph mask to differ from regular glyph mask")
	}
	diffPixels := 0
	b := maskReg.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if maskReg.AlphaAt(x, y) != maskItal.AlphaAt(x, y) {
				diffPixels++
			}
		}
	}
	if diffPixels == 0 {
		t.Fatalf("expected italic shear transform to shift pixels compared to regular glyph")
	}
	if cached, _ := headlessPipeline.ResolveStyledGlyph('I', false, true); cached != maskItal {
		t.Fatal("expected repeated italic lookup to return its cached mask")
	}
}

func TestDiscoverLocalNerdFontsReturnsNonNilSlice(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fonts := DiscoverLocalNerdFonts()
	if fonts == nil {
		t.Fatalf("expected non-nil slice from DiscoverLocalNerdFonts()")
	}
	data, err := json.Marshal(fonts)
	if err != nil {
		t.Fatalf("marshal fonts: %v", err)
	}
	if string(data) == "null" {
		t.Fatalf("expected JSON array rather than null for discovered fonts")
	}
}
