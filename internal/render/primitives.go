package render

import (
	"image"
	"image/color"
	"math"
)

// IsProceduralPrimitive returns true if rune r belongs to Box Drawing, Block Elements,
// Braille Patterns, or Powerline statusline symbols that should be rendered procedurally
// to exact cell boundaries.
func IsProceduralPrimitive(r rune) bool {
	return (r >= 0x2500 && r <= 0x257F) || // Box Drawing
		(r >= 0x2580 && r <= 0x259F) || // Block Elements
		(r >= 0x2800 && r <= 0x28FF) || // Braille Patterns
		(r >= 0xE0B0 && r <= 0xE0B7) // Powerline Triangles & Semicircles
}

// RenderProceduralPrimitive draws a pixel-aligned alpha mask of size cellW x cellH for rune r.
func RenderProceduralPrimitive(r rune, cellW, cellH int) *image.Alpha {
	mask := image.NewAlpha(image.Rect(0, 0, cellW, cellH))
	switch {
	case r >= 0x2500 && r <= 0x257F:
		drawBoxDrawing(mask, r, cellW, cellH)
	case r >= 0x2580 && r <= 0x259F:
		drawBlockElement(mask, r, cellW, cellH)
	case r >= 0x2800 && r <= 0x28FF:
		drawBraille(mask, r, cellW, cellH)
	case r >= 0xE0B0 && r <= 0xE0B7:
		drawPowerline(mask, r, cellW, cellH)
	}
	return mask
}

func fillAlphaRect(mask *image.Alpha, x0, y0, x1, y1 int, alpha uint8) {
	b := mask.Bounds()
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
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			mask.SetAlpha(x, y, color.Alpha{A: alpha})
		}
	}
}

func drawBoxDrawing(mask *image.Alpha, r rune, w, h int) {
	cx := w / 2
	cy := h / 2
	light := maxInt(1, w/8)
	heavy := maxInt(2, w/4)

	// Diagonal lines
	if r == 0x2571 || r == 0x2572 || r == 0x2573 {
		if r == 0x2571 || r == 0x2573 {
			for y := 0; y < h; y++ {
				x := w - 1 - (y * w / h)
				fillAlphaRect(mask, x-light/2, y, x+light/2+1, y+1, 0xFF)
			}
		}
		if r == 0x2572 || r == 0x2573 {
			for y := 0; y < h; y++ {
				x := (y * w) / h
				fillAlphaRect(mask, x-light/2, y, x+light/2+1, y+1, 0xFF)
			}
		}
		return
	}

	// Determine arm weights: 0=none, 1=light, 2=heavy
	up, right, down, left := boxArms(r)

	drawArmUp := func(thick int) {
		x0 := cx - thick/2
		fillAlphaRect(mask, x0, 0, x0+thick, cy+(thick+1)/2, 0xFF)
	}
	drawArmDown := func(thick int) {
		x0 := cx - thick/2
		fillAlphaRect(mask, x0, cy-thick/2, x0+thick, h, 0xFF)
	}
	drawArmLeft := func(thick int) {
		y0 := cy - thick/2
		fillAlphaRect(mask, 0, y0, cx+(thick+1)/2, y0+thick, 0xFF)
	}
	drawArmRight := func(thick int) {
		y0 := cy - thick/2
		fillAlphaRect(mask, cx-thick/2, y0, w, y0+thick, 0xFF)
	}

	if up > 0 {
		t := light
		if up >= 2 {
			t = heavy
		}
		drawArmUp(t)
	}
	if down > 0 {
		t := light
		if down >= 2 {
			t = heavy
		}
		drawArmDown(t)
	}
	if left > 0 {
		t := light
		if left >= 2 {
			t = heavy
		}
		drawArmLeft(t)
	}
	if right > 0 {
		t := light
		if right >= 2 {
			t = heavy
		}
		drawArmRight(t)
	}
}

// boxArms returns (up, right, down, left) weights for Unicode Box Drawing characters U+2500..U+257F.
func boxArms(r rune) (up, right, down, left int) {
	switch r {
	case 0x2500, 0x2504, 0x2508, 0x254C, 0x2550: // ─ ┄ ┈ ╌ ═
		return 0, 1, 0, 1
	case 0x2501, 0x2505, 0x2509, 0x254D: // ━ ┅ ┉ ╍
		return 0, 2, 0, 2
	case 0x2502, 0x2506, 0x250A, 0x254E, 0x2551: // │ ┆ ┊ ╎ ║
		return 1, 0, 1, 0
	case 0x2503, 0x2507, 0x250B, 0x254F: // ┃ ┇ ┋ ╏
		return 2, 0, 2, 0
	case 0x250C, 0x256D, 0x2552, 0x2553, 0x2554: // ┌ ╭ ╒ ╓ ╔
		return 0, 1, 1, 0
	case 0x250D, 0x250E, 0x250F: // ┍ ┎ ┏
		return 0, 2, 2, 0
	case 0x2510, 0x256E, 0x2555, 0x2556, 0x2557: // ┐ ╮ ╕ ╖ ╗
		return 0, 0, 1, 1
	case 0x2511, 0x2512, 0x2513: // ┑ ┒ ┓
		return 0, 0, 2, 2
	case 0x2514, 0x2570, 0x2558, 0x2559, 0x255A: // └ ╰ ╘ ╙ ╚
		return 1, 1, 0, 0
	case 0x2515, 0x2516, 0x2517: // ┕ ┖ ┗
		return 2, 2, 0, 0
	case 0x2518, 0x256F, 0x255B, 0x255C, 0x255D: // ┘ ╯ ╛ ╜ ╝
		return 1, 0, 0, 1
	case 0x2519, 0x251A, 0x251B: // ┙ ┚ ┛
		return 2, 0, 0, 2
	case 0x251C, 0x255E, 0x255F, 0x2560: // ├ ╞ ╟ ╠
		return 1, 1, 1, 0
	case 0x251D, 0x251E, 0x251F, 0x2520, 0x2521, 0x2522, 0x2523: // ┝..┣
		return 2, 2, 2, 0
	case 0x2524, 0x2561, 0x2562, 0x2563: // ┤ ╡ ╢ ╣
		return 1, 0, 1, 1
	case 0x2525, 0x2526, 0x2527, 0x2528, 0x2529, 0x252A, 0x252B: // ┥..┫
		return 2, 0, 2, 2
	case 0x252C, 0x2564, 0x2565, 0x2566: // ┬ ╤ ╥ ╦
		return 0, 1, 1, 1
	case 0x252D, 0x252E, 0x252F, 0x2530, 0x2531, 0x2532, 0x2533: // ┭..┳
		return 0, 2, 2, 2
	case 0x2534, 0x2567, 0x2568, 0x2569: // ┴ ╧ ╨ ╩
		return 1, 1, 0, 1
	case 0x2535, 0x2536, 0x2537, 0x2538, 0x2539, 0x253A, 0x253B: // ┵..┻
		return 2, 2, 0, 2
	case 0x253C, 0x256A, 0x256B, 0x256C: // ┼ ╪ ╫ ╬
		return 1, 1, 1, 1
	case 0x253D, 0x253E, 0x253F, 0x2540, 0x2541, 0x2542, 0x2543, 0x2544, 0x2545, 0x2546, 0x2547, 0x2548, 0x2549, 0x254A, 0x254B: // ┽..╋
		return 2, 2, 2, 2
	case 0x2574: // ╴
		return 0, 0, 0, 1
	case 0x2575: // ╵
		return 1, 0, 0, 0
	case 0x2576: // ╶
		return 0, 1, 0, 0
	case 0x2577: // ╷
		return 0, 0, 1, 0
	case 0x2578: // ╸
		return 0, 0, 0, 2
	case 0x2579: // ╹
		return 2, 0, 0, 0
	case 0x257A: // ╺
		return 0, 2, 0, 0
	case 0x257B: // ╻
		return 0, 0, 2, 0
	default:
		return 1, 1, 1, 1
	}
}

func drawBlockElement(mask *image.Alpha, r rune, w, h int) {
	switch {
	case r == 0x2580: // ▀ Upper half block
		fillAlphaRect(mask, 0, 0, w, h/2, 0xFF)
	case r >= 0x2581 && r <= 0x2588: // ▁..█ Lower 1/8..8/8 blocks
		eighths := int(r - 0x2580)
		top := h - (h*eighths)/8
		fillAlphaRect(mask, 0, top, w, h, 0xFF)
	case r >= 0x2589 && r <= 0x258F: // ▉..▏ Left 7/8..1/8 blocks
		eighths := 8 - int(r-0x2588)
		right := (w * eighths) / 8
		fillAlphaRect(mask, 0, 0, maxInt(1, right), h, 0xFF)
	case r == 0x2590: // ▐ Right half block
		fillAlphaRect(mask, w/2, 0, w, h, 0xFF)
	case r == 0x2591: // ░ Light shade
		fillAlphaRect(mask, 0, 0, w, h, 0x40)
	case r == 0x2592: // ▒ Medium shade
		fillAlphaRect(mask, 0, 0, w, h, 0x80)
	case r == 0x2593: // ▓ Dark shade
		fillAlphaRect(mask, 0, 0, w, h, 0xC0)
	case r == 0x2594: // ▔ Upper 1/8 block
		fillAlphaRect(mask, 0, 0, w, maxInt(1, h/8), 0xFF)
	case r == 0x2595: // ▕ Right 1/8 block
		fillAlphaRect(mask, w-maxInt(1, w/8), 0, w, h, 0xFF)
	case r >= 0x2596 && r <= 0x259F: // Quadrant blocks
		qMask := quadrantMask(r)
		mx := w / 2
		my := h / 2
		if qMask&1 != 0 { // Upper-left
			fillAlphaRect(mask, 0, 0, mx, my, 0xFF)
		}
		if qMask&2 != 0 { // Upper-right
			fillAlphaRect(mask, mx, 0, w, my, 0xFF)
		}
		if qMask&4 != 0 { // Lower-left
			fillAlphaRect(mask, 0, my, mx, h, 0xFF)
		}
		if qMask&8 != 0 { // Lower-right
			fillAlphaRect(mask, mx, my, w, h, 0xFF)
		}
	}
}

func quadrantMask(r rune) int {
	switch r {
	case 0x2596: // ▖ LL
		return 4
	case 0x2597: // ▗ LR
		return 8
	case 0x2598: // ▘ UL
		return 1
	case 0x2599: // ▙ UL + LL + LR
		return 1 | 4 | 8
	case 0x259A: // ▚ UL + LR
		return 1 | 8
	case 0x259B: // ▛ UL + UR + LL
		return 1 | 2 | 4
	case 0x259C: // ▜ UL + UR + LR
		return 1 | 2 | 8
	case 0x259D: // ▝ UR
		return 2
	case 0x259E: // ▞ UR + LL
		return 2 | 4
	case 0x259F: // ▟ UR + LL + LR
		return 2 | 4 | 8
	default:
		return 0
	}
}

func drawBraille(mask *image.Alpha, r rune, w, h int) {
	bits := int(r - 0x2800)
	if bits == 0 {
		return
	}
	dotW := maxInt(2, w/4)
	dotH := maxInt(2, h/8)
	colX := [2]int{w/4 - dotW/2, (3*w)/4 - dotW/2}
	rowY := [4]int{
		(1*h)/8 - dotH/2,
		(3*h)/8 - dotH/2,
		(5*h)/8 - dotH/2,
		(7*h)/8 - dotH/2,
	}
	dotCoords := [8][2]int{
		{colX[0], rowY[0]}, // bit 0: dot 1
		{colX[0], rowY[1]}, // bit 1: dot 2
		{colX[0], rowY[2]}, // bit 2: dot 3
		{colX[1], rowY[0]}, // bit 3: dot 4
		{colX[1], rowY[1]}, // bit 4: dot 5
		{colX[1], rowY[2]}, // bit 5: dot 6
		{colX[0], rowY[3]}, // bit 6: dot 7
		{colX[1], rowY[3]}, // bit 7: dot 8
	}
	for b := 0; b < 8; b++ {
		if bits&(1<<b) != 0 {
			x0, y0 := dotCoords[b][0], dotCoords[b][1]
			fillAlphaRect(mask, x0, y0, x0+dotW, y0+dotH, 0xFF)
		}
	}
}

func drawPowerline(mask *image.Alpha, r rune, w, h int) {
	midY := float64(h) / 2.0
	switch r {
	case 0xE0B0: // Solid right-pointing triangle
		for y := 0; y < h; y++ {
			dist := math.Abs(float64(y)+0.5-midY) / midY
			maxX := int(math.Round(float64(w) * (1.0 - dist)))
			fillAlphaRect(mask, 0, y, maxX, y+1, 0xFF)
		}
	case 0xE0B1: // Thin right-pointing chevron
		for y := 0; y < h; y++ {
			dist := math.Abs(float64(y)+0.5-midY) / midY
			x := int(math.Round(float64(w-1) * (1.0 - dist)))
			fillAlphaRect(mask, x-1, y, x+1, y+1, 0xFF)
		}
	case 0xE0B2: // Solid left-pointing triangle
		for y := 0; y < h; y++ {
			dist := math.Abs(float64(y)+0.5-midY) / midY
			minX := int(math.Round(float64(w) * dist))
			fillAlphaRect(mask, minX, y, w, y+1, 0xFF)
		}
	case 0xE0B3: // Thin left-pointing chevron
		for y := 0; y < h; y++ {
			dist := math.Abs(float64(y)+0.5-midY) / midY
			x := int(math.Round(float64(w-1) * dist))
			fillAlphaRect(mask, x-1, y, x+1, y+1, 0xFF)
		}
	default: // Semicircles E0B4..E0B7
		for y := 0; y < h; y++ {
			dy := (float64(y) + 0.5 - midY) / midY
			if dy*dy > 1 {
				continue
			}
			dx := math.Sqrt(1.0 - dy*dy)
			if r == 0xE0B4 || r == 0xE0B5 {
				fillAlphaRect(mask, 0, y, int(math.Round(float64(w)*dx)), y+1, 0xFF)
			} else {
				fillAlphaRect(mask, int(math.Round(float64(w)*(1.0-dx))), y, w, y+1, 0xFF)
			}
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
