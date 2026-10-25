package render

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CropRegion defines a 0-based rectangular sub-grid in terminal cells (Col, Row, Width, Height).
type CropRegion struct {
	Col    int `json:"col"`
	Row    int `json:"row"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// ParseCropRegion parses a "col,row,w,h" specification string into a CropRegion.
func ParseCropRegion(spec string) (*CropRegion, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	parts := strings.Split(spec, ",")
	if len(parts) != 4 {
		return nil, fmt.Errorf("invalid --region %q: expected col,row,w,h (e.g. 10,5,40,12)", spec)
	}
	vals := make([]int, 4)
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return nil, fmt.Errorf("invalid --region %q: %w", spec, err)
		}
		vals[i] = v
	}
	if vals[0] < 0 || vals[1] < 0 || vals[2] <= 0 || vals[3] <= 0 {
		return nil, fmt.Errorf("invalid --region %q: col/row must be >= 0 and w/h must be > 0", spec)
	}
	return &CropRegion{
		Col:    vals[0],
		Row:    vals[1],
		Width:  vals[2],
		Height: vals[3],
	}, nil
}

// RasterOptions configures ANSI-to-PNG screenshot rendering.
type RasterOptions struct {
	Session       string
	ANSI          string
	Cols          int
	Rows          int
	CursorX       int
	CursorY       int
	CursorVisible bool
	ShowCursor    bool
	Ruler         bool
	Region        *CropRegion
	Scale         float64
	Font          string
	FontSize      float64
	Theme         string
	OutputDir     string
}

var (
	pipelineCacheMu sync.Mutex
	pipelineCache   = make(map[string]*FontPipeline)
)

// GetFontPipeline returns a cached FontPipeline for the given font preference and size.
func GetFontPipeline(preferredFont string, fontSize float64) *FontPipeline {
	if fontSize <= 0 {
		fontSize = 14.0
	}
	key := fmt.Sprintf("%s@%.2f", preferredFont, fontSize)
	pipelineCacheMu.Lock()
	defer pipelineCacheMu.Unlock()
	if p, ok := pipelineCache[key]; ok {
		return p
	}
	p := NewFontPipeline(preferredFont, fontSize)
	pipelineCache[key] = p
	return p
}

// Rasterize builds a CellGrid from opts.ANSI and renders it to an *image.RGBA buffer
// with optional synthetic cursor highlighting, coordinate ruler margins, region cropping, and scaling.
func Rasterize(opts RasterOptions) *image.RGBA {
	theme := ResolveTheme(opts.Theme)
	grid := ParseANSI(opts.ANSI, opts.Cols, opts.Rows, theme)
	grid.CursorX = opts.CursorX
	grid.CursorY = opts.CursorY
	grid.CursorVisible = opts.CursorVisible

	if opts.Region != nil {
		grid = cropCellGrid(grid, opts.Region)
	}

	pipeline := GetFontPipeline(opts.Font, opts.FontSize)
	img := RasterizeGrid(grid, pipeline, opts.ShowCursor, opts.Ruler)
	if opts.Scale > 0 && opts.Scale != 1.0 {
		dstW := int(math.Round(float64(img.Bounds().Dx()) * opts.Scale))
		dstH := int(math.Round(float64(img.Bounds().Dy()) * opts.Scale))
		if dstW > 0 && dstH > 0 {
			img = scaleRGBA(img, dstW, dstH)
		}
	}
	return img
}

func cropCellGrid(grid *CellGrid, reg *CropRegion) *CellGrid {
	startCol := reg.Col
	if startCol < 0 {
		startCol = 0
	}
	if startCol >= grid.Cols {
		startCol = grid.Cols - 1
	}
	startRow := reg.Row
	if startRow < 0 {
		startRow = 0
	}
	if startRow >= grid.Rows {
		startRow = grid.Rows - 1
	}

	endCol := startCol + reg.Width
	if endCol > grid.Cols {
		endCol = grid.Cols
	}
	endRow := startRow + reg.Height
	if endRow > grid.Rows {
		endRow = grid.Rows
	}

	subCols := endCol - startCol
	subRows := endRow - startRow
	sub := NewCellGrid(subCols, subRows, grid.Theme)
	sub.OffsetCol = startCol
	sub.OffsetRow = startRow
	sub.CursorX = grid.CursorX - startCol
	sub.CursorY = grid.CursorY - startRow
	sub.CursorVisible = grid.CursorVisible
	for r := 0; r < subRows; r++ {
		copy(sub.Cells[r], grid.Cells[startRow+r][startCol:endCol])
	}
	return sub
}

func scaleRGBA(src *image.RGBA, dstW, dstH int) *image.RGBA {
	srcB := src.Bounds()
	srcW := srcB.Dx()
	srcH := srcB.Dy()
	if srcW <= 0 || srcH <= 0 || (srcW == dstW && srcH == dstH) {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for dy := 0; dy < dstH; dy++ {
		sy := dy * srcH / dstH
		if sy >= srcH {
			sy = srcH - 1
		}
		sRow := sy * src.Stride
		dRow := dy * dst.Stride
		for dx := 0; dx < dstW; dx++ {
			sx := dx * srcW / dstW
			if sx >= srcW {
				sx = srcW - 1
			}
			sIdx := sRow + sx*4
			dIdx := dRow + dx*4
			copy(dst.Pix[dIdx:dIdx+4], src.Pix[sIdx:sIdx+4])
		}
	}
	return dst
}

// RasterizeGrid renders a parsed CellGrid into an *image.RGBA image.
func RasterizeGrid(grid *CellGrid, p *FontPipeline, showCursor bool, ruler bool) *image.RGBA {
	cw := p.CellWidth
	ch := p.CellHeight

	originX := 0
	originY := 0
	if ruler {
		originX = 4 * cw
		originY = ch
	}

	imgW := originX + grid.Cols*cw
	imgH := originY + grid.Rows*ch
	img := image.NewRGBA(image.Rect(0, 0, imgW, imgH))

	if ruler {
		drawRulerOverlay(img, grid, p, originX, originY)
	}

	for r := 0; r < grid.Rows; r++ {
		py := originY + r*ch
		rowCells := grid.Cells[r]
		for c := 0; c < grid.Cols; c++ {
			px := originX + c*cw
			cell := rowCells[c]
			fg, bg := cell.EffectiveColors()

			if showCursor && grid.CursorVisible && c == grid.CursorX && r == grid.CursorY {
				bg = grid.Theme.CursorBG
				fg = grid.Theme.CursorFG
			}

			fillRGBARect(img, px, py, px+cw, py+ch, bg)

			if cell.Rune != ' ' && cell.Rune != 0 {
				mask, _ := p.ResolveStyledGlyph(cell.Rune, cell.Bold, cell.Italic)
				blitAlphaMask(img, px, py, mask, fg)
			}

			if cell.Underline {
				uy := py + ch - 2
				fillRGBARect(img, px, uy, px+cw, uy+1, fg)
			}
		}
	}

	return img
}

func drawRulerOverlay(img *image.RGBA, grid *CellGrid, p *FontPipeline, originX, originY int) {
	cw := p.CellWidth
	ch := p.CellHeight
	gutterBG := color.RGBA{R: 0x19, G: 0x1A, B: 0x21, A: 0xFF}
	gutterFG := color.RGBA{R: 0x8B, G: 0xE9, B: 0xFD, A: 0xFF}
	borderCol := color.RGBA{R: 0x62, G: 0x72, B: 0xA4, A: 0xFF}

	// Fill top and left ruler gutters
	fillRGBARect(img, 0, 0, img.Bounds().Dx(), originY, gutterBG)
	fillRGBARect(img, 0, 0, originX, img.Bounds().Dy(), gutterBG)

	// Draw 1px separator lines along the inner edge of the ruler
	fillRGBARect(img, 0, originY-1, img.Bounds().Dx(), originY, borderCol)
	fillRGBARect(img, originX-1, 0, originX, img.Bounds().Dy(), borderCol)

	// Column numbers along top ruler (every 10 columns, plus ticks every 5)
	for c := 0; c < grid.Cols; c++ {
		absCol := grid.OffsetCol + c
		px := originX + c*cw
		if absCol%10 == 0 || c == 0 {
			label := strconv.Itoa(absCol)
			for i, chRune := range label {
				if c+i >= grid.Cols {
					break
				}
				mask, _ := p.ResolveGlyph(chRune, false)
				blitAlphaMask(img, px+i*cw, 0, mask, gutterFG)
			}
			fillRGBARect(img, px, originY-3, px+1, originY, gutterFG)
		} else if absCol%5 == 0 {
			fillRGBARect(img, px, originY-2, px+1, originY, borderCol)
		}
	}

	// Row numbers along left ruler
	for r := 0; r < grid.Rows; r++ {
		absRow := grid.OffsetRow + r
		py := originY + r*ch
		label := fmt.Sprintf("%3d", absRow)
		for i, chRune := range label {
			if chRune == ' ' {
				continue
			}
			mask, _ := p.ResolveGlyph(chRune, false)
			blitAlphaMask(img, i*cw, py, mask, gutterFG)
		}
	}
}

func fillRGBARect(img *image.RGBA, x0, y0, x1, y1 int, col color.RGBA) {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}

	stride := img.Stride
	pix := img.Pix
	// Fill first scanline and copy for subsequent scanlines
	firstRowOffset := y0*stride + x0*4
	widthBytes := (x1 - x0) * 4
	for i := 0; i < widthBytes; i += 4 {
		pix[firstRowOffset+i] = col.R
		pix[firstRowOffset+i+1] = col.G
		pix[firstRowOffset+i+2] = col.B
		pix[firstRowOffset+i+3] = col.A
	}
	firstLine := pix[firstRowOffset : firstRowOffset+widthBytes]
	for y := y0 + 1; y < y1; y++ {
		rowOffset := y*stride + x0*4
		copy(pix[rowOffset:rowOffset+widthBytes], firstLine)
	}
}

func blitAlphaMask(dst *image.RGBA, dstX, dstY int, mask *image.Alpha, fg color.RGBA) {
	if mask == nil {
		return
	}
	mb := mask.Bounds()
	db := dst.Bounds()
	w := mb.Dx()
	h := mb.Dy()

	for y := 0; y < h; y++ {
		py := dstY + y
		if py < db.Min.Y || py >= db.Max.Y {
			continue
		}
		mRow := y * mask.Stride
		dRow := py * dst.Stride
		for x := 0; x < w; x++ {
			a := mask.Pix[mRow+x]
			if a == 0 {
				continue
			}
			px := dstX + x
			if px < db.Min.X || px >= db.Max.X {
				continue
			}
			dIdx := dRow + px*4
			if a == 0xFF {
				dst.Pix[dIdx] = fg.R
				dst.Pix[dIdx+1] = fg.G
				dst.Pix[dIdx+2] = fg.B
				dst.Pix[dIdx+3] = 0xFF
			} else {
				invA := uint16(255 - a)
				alpha := uint16(a)
				dst.Pix[dIdx] = uint8((uint16(dst.Pix[dIdx])*invA + uint16(fg.R)*alpha) / 255)
				dst.Pix[dIdx+1] = uint8((uint16(dst.Pix[dIdx+1])*invA + uint16(fg.G)*alpha) / 255)
				dst.Pix[dIdx+2] = uint8((uint16(dst.Pix[dIdx+2])*invA + uint16(fg.B)*alpha) / 255)
				dst.Pix[dIdx+3] = 0xFF
			}
		}
	}
}

var fastPNGEncoder = &png.Encoder{
	CompressionLevel: png.BestSpeed,
}

// EncodePNG encodes an RGBA image into PNG bytes using BestSpeed compression.
func EncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := fastPNGEncoder.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderPNG renders opts to PNG bytes in memory.
func RenderPNG(opts RasterOptions) ([]byte, error) {
	img := Rasterize(opts)
	return EncodePNG(img)
}

// SaveScreenshot renders opts to a PNG file at targetPath (or in opts.OutputDir if targetPath is "auto")
// and returns the resolved file path and PNG bytes.
func SaveScreenshot(opts RasterOptions, targetPath string) (string, []byte, error) {
	pngBytes, err := RenderPNG(opts)
	if err != nil {
		return "", nil, err
	}

	outPath := targetPath
	if outPath == "" || outPath == "auto" {
		dir := opts.OutputDir
		if dir == "" {
			dir = filepath.Join(os.TempDir(), "taimux-shots")
		}
		session := opts.Session
		if session == "" {
			session = "session"
		}
		outPath = filepath.Join(dir, fmt.Sprintf("%s-%d.png", session, time.Now().UnixNano()))
	}

	absPath, err := filepath.Abs(outPath)
	if err == nil {
		outPath = absPath
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", nil, fmt.Errorf("create screenshot directory: %w", err)
	}
	if err := os.WriteFile(outPath, pngBytes, 0o644); err != nil {
		return "", nil, fmt.Errorf("write screenshot %s: %w", outPath, err)
	}
	return outPath, pngBytes, nil
}
