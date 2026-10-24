package render

import (
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// GlyphStage identifies which stage of the 4-stage pipeline resolved a glyph.
type GlyphStage int

const (
	StageProcedural GlyphStage = 1
	StageLocalFont  GlyphStage = 2
	StageEmbedded   GlyphStage = 3
	StageOSFallback GlyphStage = 4
)

type glyphCacheKey struct {
	r      rune
	bold   bool
	italic bool
}

type cachedGlyph struct {
	mask  *image.Alpha
	stage GlyphStage
}

type facePair struct {
	sfntReg  *opentype.Font
	faceReg  font.Face
	sfntBold *opentype.Font
	faceBold font.Face
	source   string
}

func (fp *facePair) hasGlyph(r rune) bool {
	if fp == nil || fp.sfntReg == nil {
		return false
	}
	var buf sfnt.Buffer
	idx, err := fp.sfntReg.GlyphIndex(&buf, r)
	return err == nil && idx != 0
}

// FontPipeline implements the 4-stage glyph resolution pipeline with bitmap caching:
//  1. Procedural geometric primitives (Box Drawing, Block Elements, Braille, Powerline)
//  2. User-configured or auto-discovered local Nerd Font / terminal font
//  3. Embedded Go Mono + embedded Nerd Symbols PUA fallback
//  4. OS system fallback font
type FontPipeline struct {
	CellWidth  int
	CellHeight int
	Baseline   int

	localFont    *facePair
	embeddedFont *facePair
	osFont       *facePair

	mu    sync.Mutex
	cache map[glyphCacheKey]cachedGlyph
}

// NewFontPipeline initializes the 4-stage font resolution pipeline for the given font preference and point size.
func NewFontPipeline(preferredFont string, fontSize float64) *FontPipeline {
	if fontSize <= 0 {
		fontSize = 14.0
	}

	embedded := loadEmbeddedGoMono(fontSize)
	local := discoverAndLoadLocalFont(preferredFont, fontSize)
	osFallback := discoverAndLoadOSFallback(fontSize)

	cellW := int(fontSize * 0.62)
	if cellW < 8 {
		cellW = 8
	}
	cellH := int(fontSize * 1.45)
	if cellH < 16 {
		cellH = 16
	}
	baseline := (cellH * 78) / 100

	return &FontPipeline{
		CellWidth:    cellW,
		CellHeight:   cellH,
		Baseline:     baseline,
		localFont:    local,
		embeddedFont: embedded,
		osFont:       osFallback,
		cache:        make(map[glyphCacheKey]cachedGlyph, 512),
	}
}

// LocalFontSource returns the file path of the loaded Stage 2 local font, or empty string if none.
func (p *FontPipeline) LocalFontSource() string {
	if p.localFont == nil {
		return ""
	}
	return p.localFont.source
}

// ResolveGlyph returns the cached alpha mask and the stage that resolved rune r.
func (p *FontPipeline) ResolveGlyph(r rune, bold bool) (*image.Alpha, GlyphStage) {
	return p.ResolveStyledGlyph(r, bold, false)
}

// ResolveStyledGlyph returns the cached alpha mask (including bold and italic styling)
// and the stage that resolved rune r.
func (p *FontPipeline) ResolveStyledGlyph(r rune, bold, italic bool) (*image.Alpha, GlyphStage) {
	p.mu.Lock()
	defer p.mu.Unlock()

	key := glyphCacheKey{r: r, bold: bold, italic: italic}
	if hit, ok := p.cache[key]; ok {
		return hit.mask, hit.stage
	}

	mask, stage := p.rasterizeUncached(r, bold, italic)
	p.cache[key] = cachedGlyph{mask: mask, stage: stage}
	return mask, stage
}

func (p *FontPipeline) rasterizeUncached(r rune, bold, italic bool) (*image.Alpha, GlyphStage) {
	// Stage 1: Procedural cell primitives
	if IsProceduralPrimitive(r) {
		return RenderProceduralPrimitive(r, p.CellWidth, p.CellHeight), StageProcedural
	}

	// Stage 2: Local Nerd Font / configured terminal font
	if p.localFont != nil && p.localFont.hasGlyph(r) {
		return p.rasterizeFromFacePair(p.localFont, r, bold, italic), StageLocalFont
	}

	// Stage 3a: Embedded monospace font (Go Mono)
	if p.embeddedFont != nil && p.embeddedFont.hasGlyph(r) {
		return p.rasterizeFromFacePair(p.embeddedFont, r, bold, italic), StageEmbedded
	}

	// Stage 3b: Embedded Nerd Font Symbols fallback (PUA & icon ranges)
	if isNerdSymbolRune(r) {
		return renderEmbeddedNerdSymbol(r, p.CellWidth, p.CellHeight), StageEmbedded
	}

	// Stage 4: OS system fallback font
	if p.osFont != nil && p.osFont.hasGlyph(r) {
		return p.rasterizeFromFacePair(p.osFont, r, bold, italic), StageOSFallback
	}

	// Final fallback: draw via embedded symbol emblem so no glyph is ever blank
	return renderEmbeddedNerdSymbol(r, p.CellWidth, p.CellHeight), StageEmbedded
}

func (p *FontPipeline) rasterizeFromFacePair(fp *facePair, r rune, bold, italic bool) *image.Alpha {
	face := fp.faceReg
	if bold && fp.faceBold != nil {
		face = fp.faceBold
	}
	mask := image.NewAlpha(image.Rect(0, 0, p.CellWidth, p.CellHeight))
	d := &font.Drawer{
		Dst:  mask,
		Src:  image.NewUniform(color.Alpha{A: 0xFF}),
		Face: face,
		Dot:  fixed.P(0, p.Baseline),
	}
	d.DrawString(string(r))

	// If bold was requested on a face without a dedicated bold file, synthesize 1px horizontal emboldening.
	if bold && fp.faceBold == fp.faceReg {
		emboldenMask(mask)
	}
	if italic {
		shearItalicMask(mask)
	}
	return mask
}

func shearItalicMask(mask *image.Alpha) {
	b := mask.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 2 || h <= 2 {
		return
	}
	midY := h / 2
	rowBuf := make([]uint8, w)
	for y := 0; y < h; y++ {
		// Upper rows shift slightly right (+1 px), lower rows shift slightly left (-1 px).
		shift := (midY - y) / maxInt(1, h/3)
		if shift == 0 {
			continue
		}
		for x := 0; x < w; x++ {
			srcX := x - shift
			if srcX >= 0 && srcX < w {
				rowBuf[x] = mask.AlphaAt(b.Min.X+srcX, b.Min.Y+y).A
			} else {
				rowBuf[x] = 0
			}
		}
		for x := 0; x < w; x++ {
			mask.SetAlpha(b.Min.X+x, b.Min.Y+y, color.Alpha{A: rowBuf[x]})
		}
	}
}

func emboldenMask(mask *image.Alpha) {
	b := mask.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Max.X - 1; x > b.Min.X; x-- {
			cur := mask.AlphaAt(x, y).A
			left := mask.AlphaAt(x-1, y).A
			if left > cur {
				mask.SetAlpha(x, y, color.Alpha{A: left})
			}
		}
	}
}

func isNerdSymbolRune(r rune) bool {
	return (r >= 0xE000 && r <= 0xF8FF) || // BMP Private Use Area (Nerd Fonts: Powerline, Devicons, FA, Octicons)
		(r >= 0xF0000 && r <= 0xFFFFD) || // Supplementary Private Use Area-A (Material Design Icons)
		(r >= 0x2190 && r <= 0x27BF) // Arrows, Math, Technical, Dingbats
}

// renderEmbeddedNerdSymbol renders crisp icon glyphs for Nerd Font symbols in headless environments
// where no local Nerd Font TTF is installed on disk.
func renderEmbeddedNerdSymbol(r rune, w, h int) *image.Alpha {
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	padX := maxInt(1, w/6)
	padY := maxInt(2, h/5)
	x0, y0 := padX, padY
	x1, y1 := w-padX, h-padY
	if x1 <= x0+2 {
		x0, x1 = 1, w-1
	}
	if y1 <= y0+2 {
		y0, y1 = 1, h-1
	}

	switch r {
	case 0xF07B, 0xF07C, 0xE5FF: // Folder icon
		tabW := maxInt(2, (x1-x0)/2)
		fillAlphaRect(mask, x0, y0, x0+tabW, y0+2, 0xFF)
		fillAlphaRect(mask, x0, y0+2, x1, y1, 0xFF)
	case 0xE0A0, 0xF126: // Git branch icon
		stemW := maxInt(1, w/5)
		fillAlphaRect(mask, x0, y0, x0+stemW, y1, 0xFF)
		fillAlphaRect(mask, x1-stemW, y0, x1, (y0+y1)/2, 0xFF)
		fillAlphaRect(mask, x0, (y0+y1)/2-1, x1, (y0+y1)/2+1, 0xFF)
	default:
		// Distinct icon badge with rune-derived internal cutout pattern so every icon is visible and deterministic
		draw.Draw(mask, image.Rect(x0, y0, x1, y1), image.NewUniform(color.Alpha{A: 0xFF}), image.Point{}, draw.Src)
		innerX0, innerY0 := x0+1, y0+1
		innerX1, innerY1 := x1-1, y1-1
		if innerX1 > innerX0 && innerY1 > innerY0 {
			fillAlphaRect(mask, innerX0, innerY0, innerX1, innerY1, 0x30)
			// Carve deterministic 2x2 emblem inside based on rune bits
			midX := (innerX0 + innerX1) / 2
			midY := (innerY0 + innerY1) / 2
			if r&1 != 0 {
				fillAlphaRect(mask, innerX0, innerY0, midX, midY, 0xFF)
			}
			if r&2 != 0 {
				fillAlphaRect(mask, midX, innerY0, innerX1, midY, 0xFF)
			}
			if r&4 != 0 {
				fillAlphaRect(mask, innerX0, midY, midX, innerY1, 0xFF)
			}
			if r&8 != 0 {
				fillAlphaRect(mask, midX, midY, innerX1, innerY1, 0xFF)
			}
		}
	}
	return mask
}

func loadEmbeddedGoMono(size float64) *facePair {
	fReg, err := opentype.Parse(gomono.TTF)
	if err != nil {
		return nil
	}
	faceReg, err := opentype.NewFace(fReg, &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil
	}

	fBold, err := opentype.Parse(gomonobold.TTF)
	var faceBold font.Face = faceReg
	if err == nil {
		if fb, err := opentype.NewFace(fBold, &opentype.FaceOptions{
			Size:    size,
			DPI:     72,
			Hinting: font.HintingFull,
		}); err == nil {
			faceBold = fb
		}
	}

	return &facePair{
		sfntReg:  fReg,
		faceReg:  faceReg,
		sfntBold: fBold,
		faceBold: faceBold,
		source:   "embedded:gomono",
	}
}

func discoverAndLoadLocalFont(preferred string, size float64) *facePair {
	candidates := findLocalFontCandidates(preferred)
	for _, path := range candidates {
		if fp := loadFontFile(path, size); fp != nil {
			return fp
		}
	}
	return nil
}

func standardFontDirs() []string {
	home, _ := os.UserHomeDir()
	return []string{
		filepath.Join(home, "Library", "Fonts"),
		"/Library/Fonts",
		filepath.Join(home, ".local", "share", "fonts"),
		"/usr/share/fonts",
	}
}

// DiscoverLocalNerdFonts scans standard OS font directories and returns paths of installed Nerd Fonts.
func DiscoverLocalNerdFonts() []string {
	var found []string
	for _, dir := range standardFontDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			lower := strings.ToLower(e.Name())
			if (strings.HasSuffix(lower, ".ttf") || strings.HasSuffix(lower, ".otf")) && strings.Contains(lower, "nerdfont") {
				found = append(found, filepath.Join(dir, e.Name()))
			}
		}
	}
	return found
}

func findLocalFontCandidates(preferred string) []string {
	var candidates []string
	pref := strings.TrimSpace(preferred)
	if pref != "" {
		if _, err := os.Stat(pref); err == nil {
			candidates = append(candidates, pref)
		}
	}

	normalizedPref := strings.ToLower(strings.ReplaceAll(pref, " ", ""))
	var nerdMonoMatches []string
	var nerdAnyMatches []string

	for _, dir := range standardFontDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			lower := strings.ToLower(name)
			if !strings.HasSuffix(lower, ".ttf") && !strings.HasSuffix(lower, ".otf") {
				continue
			}
			full := filepath.Join(dir, name)
			if normalizedPref != "" && strings.Contains(strings.ReplaceAll(lower, " ", ""), normalizedPref) {
				if strings.Contains(lower, "regular") {
					candidates = append([]string{full}, candidates...)
				} else {
					candidates = append(candidates, full)
				}
				continue
			}
			if strings.Contains(lower, "nerdfontmono") && strings.Contains(lower, "regular") {
				nerdMonoMatches = append(nerdMonoMatches, full)
			} else if strings.Contains(lower, "nerdfont") && strings.Contains(lower, "regular") {
				nerdAnyMatches = append(nerdAnyMatches, full)
			}
		}
	}

	candidates = append(candidates, nerdMonoMatches...)
	candidates = append(candidates, nerdAnyMatches...)
	return candidates
}

func discoverAndLoadOSFallback(size float64) *facePair {
	osPaths := []string{
		"/Library/Fonts/Arial Unicode.ttf",
		"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
		"/usr/share/fonts/TTF/DejaVuSansMono.ttf",
	}
	for _, p := range osPaths {
		if fp := loadFontFile(p, size); fp != nil {
			return fp
		}
	}
	return nil
}

func loadFontFile(path string, size float64) *facePair {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	fReg, err := opentype.Parse(data)
	if err != nil {
		return nil
	}
	faceReg, err := opentype.NewFace(fReg, &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil
	}

	faceBold := faceReg
	boldPath := strings.Replace(path, "Regular", "Bold", 1)
	if boldPath != path {
		if bData, err := os.ReadFile(boldPath); err == nil {
			if fBold, err := opentype.Parse(bData); err == nil {
				if fb, err := opentype.NewFace(fBold, &opentype.FaceOptions{
					Size:    size,
					DPI:     72,
					Hinting: font.HintingFull,
				}); err == nil {
					faceBold = fb
				}
			}
		}
	}

	return &facePair{
		sfntReg:  fReg,
		faceReg:  faceReg,
		faceBold: faceBold,
		source:   path,
	}
}
