package render

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestRasterizeCursorHighlightAndRuler(t *testing.T) {
	opts := RasterOptions{
		Session:       "ui",
		ANSI:          "\x1b[1;32m┌──────────┐\x1b[0m\n\x1b[1;32m│\x1b[0m \ue0b0 TUI \uf07b  \x1b[1;32m│\x1b[0m\n\x1b[1;32m└──────────┘\x1b[0m",
		Cols:          80,
		Rows:          24,
		CursorX:       4,
		CursorY:       1,
		CursorVisible: true,
		ShowCursor:    true,
		Ruler:         false,
		FontSize:      14.0,
	}

	imgNoRuler := Rasterize(opts)
	p := GetFontPipeline(opts.Font, opts.FontSize)
	wantW := opts.Cols * p.CellWidth
	wantH := opts.Rows * p.CellHeight
	if imgNoRuler.Bounds().Dx() != wantW || imgNoRuler.Bounds().Dy() != wantH {
		t.Fatalf("unexpected image dimensions without ruler: got %dx%d, want %dx%d",
			imgNoRuler.Bounds().Dx(), imgNoRuler.Bounds().Dy(), wantW, wantH)
	}

	// Verify cursor cell background at (CursorX=4, CursorY=1) is highlighted with Theme.CursorBG
	theme := DraculaTheme()
	cursorCornerColor := imgNoRuler.RGBAAt(opts.CursorX*p.CellWidth, opts.CursorY*p.CellHeight)
	if cursorCornerColor != theme.CursorBG {
		t.Fatalf("expected cursor cell top-left pixel to be CursorBG %+v, got %+v", theme.CursorBG, cursorCornerColor)
	}

	// Enable ruler and verify expanded dimensions + valid PNG save
	opts.Ruler = true
	tmpFile := filepath.Join(t.TempDir(), "shot.png")
	savedPath, pngData, err := SaveScreenshot(opts, tmpFile)
	if err != nil {
		t.Fatalf("SaveScreenshot failed: %v", err)
	}
	if savedPath != tmpFile {
		t.Fatalf("expected savedPath=%q, got %q", tmpFile, savedPath)
	}
	if _, err := os.Stat(savedPath); err != nil {
		t.Fatalf("expected PNG file to exist: %v", err)
	}

	decoded, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatalf("failed to decode generated PNG: %v", err)
	}
	wantRulerW := (opts.Cols + 4) * p.CellWidth
	wantRulerH := (opts.Rows + 1) * p.CellHeight
	if decoded.Bounds().Dx() != wantRulerW || decoded.Bounds().Dy() != wantRulerH {
		t.Fatalf("unexpected PNG dimensions with ruler: got %dx%d, want %dx%d",
			decoded.Bounds().Dx(), decoded.Bounds().Dy(), wantRulerW, wantRulerH)
	}
}

func TestRasterize120x36WithRulerNonEmpty(t *testing.T) {
	opts := RasterOptions{
		Session:       "bench",
		ANSI:          "\x1b[38;5;212m╭──────────────────────────────────────────────────────────╮\x1b[0m\n│ \uf07b src/main.go   \ue0b0 \x1b[1;32mPASS\x1b[0m   ⠋ Running agent harness... │\n╰──────────────────────────────────────────────────────────╯",
		Cols:          120,
		Rows:          36,
		CursorX:       10,
		CursorY:       2,
		CursorVisible: true,
		ShowCursor:    true,
		Ruler:         true,
		FontSize:      14.0,
	}

	pngBytes, err := RenderPNG(opts)
	if err != nil {
		t.Fatalf("RenderPNG failed: %v", err)
	}
	if len(pngBytes) == 0 {
		t.Fatalf("expected non-empty PNG bytes")
	}
}

func BenchmarkRasterize120x36WithRuler(b *testing.B) {
	opts := RasterOptions{
		Session:       "bench",
		ANSI:          "\x1b[38;5;212m╭──────────────────────────────────────────────────────────╮\x1b[0m\n│ \uf07b src/main.go   \ue0b0 \x1b[1;32mPASS\x1b[0m   ⠋ Running agent harness... │\n╰──────────────────────────────────────────────────────────╯",
		Cols:          120,
		Rows:          36,
		CursorX:       10,
		CursorY:       2,
		CursorVisible: true,
		ShowCursor:    true,
		Ruler:         true,
		FontSize:      14.0,
	}
	// Warm up font pipeline & glyph cache.
	if _, err := RenderPNG(opts); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := RenderPNG(opts); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRasterizeRegionCropAndScale(t *testing.T) {
	reg, err := ParseCropRegion("10,5,40,12")
	if err != nil {
		t.Fatalf("ParseCropRegion failed: %v", err)
	}
	if reg.Col != 10 || reg.Row != 5 || reg.Width != 40 || reg.Height != 12 {
		t.Fatalf("unexpected parsed region: %+v", reg)
	}

	if _, err := ParseCropRegion("invalid"); err == nil {
		t.Fatalf("expected error for invalid region spec")
	}

	p := GetFontPipeline("", 14.0)
	opts := RasterOptions{
		Session:  "crop-test",
		ANSI:     "hello world",
		Cols:     120,
		Rows:     36,
		Region:   reg,
		Scale:    2.0,
		Ruler:    false,
		FontSize: 14.0,
	}

	pngBytes, err := RenderPNG(opts)
	if err != nil {
		t.Fatalf("RenderPNG with Region and Scale failed: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}

	wantW := 40 * p.CellWidth * 2
	wantH := 12 * p.CellHeight * 2
	if decoded.Bounds().Dx() != wantW || decoded.Bounds().Dy() != wantH {
		t.Fatalf("unexpected cropped+scaled PNG dimensions: got %dx%d, want %dx%d",
			decoded.Bounds().Dx(), decoded.Bounds().Dy(), wantW, wantH)
	}
}
