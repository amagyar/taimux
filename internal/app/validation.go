package app

import (
	"math"
	"regexp"
	"time"

	"github.com/adev/taimux/internal/render"
)

func validateObservation(waitFor, waitForNew string, settle, timeout time.Duration, scrollback int) error {
	for field, expr := range map[string]string{"wait_for": waitFor, "wait_for_new": waitForNew} {
		if expr != "" {
			if _, err := regexp.Compile("(?m)" + expr); err != nil {
				return invalid(field, err.Error())
			}
		}
	}
	if settle < 0 {
		return invalid("settle", "must be nonnegative")
	}
	if settle > 24*time.Hour || timeout > 24*time.Hour {
		return invalid("timeout", "observation durations must not exceed 24 hours")
	}
	if timeout < 0 {
		return invalid("timeout", "must be nonnegative")
	}
	if scrollback < 0 {
		return invalid("scrollback", "must be nonnegative")
	}
	return nil
}

// ValidateScreenshot runs before a terminal action, so invalid render options
// cannot leave input partially applied. Capture pagination is a separate API.
func ValidateScreenshot(region string, scale, fontSize float64, cols, rows int, ruler bool) error {
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 0 || scale > 16 {
		return invalid("scale", "must be greater than 0 and at most 16")
	}
	if scale == 0 {
		scale = 1
	}
	if math.IsNaN(fontSize) || math.IsInf(fontSize, 0) || fontSize < 0 || fontSize > 128 {
		return invalid("font_size", "must be between 0 and 128")
	}
	if fontSize == 0 {
		fontSize = 14
	}
	crop, err := render.ParseCropRegion(region)
	if err != nil {
		return invalid("region", err.Error())
	}
	if cols <= 0 || rows <= 0 || cols > 4096 || rows > 4096 {
		return invalid("viewport", "dimensions must be between 1 and 4096 cells")
	}
	// The current rasterizer allocates its source image before cropping/scaling.
	// A tiny requested crop must not bypass that source allocation budget.
	baseCols, baseRows := cols, rows
	if ruler {
		baseCols += 4
		baseRows++
	}
	baseWidth := float64(baseCols) * math.Max(8, math.Floor(fontSize*.62))
	baseHeight := float64(baseRows) * math.Max(16, math.Floor(fontSize*1.45))
	if baseWidth > 32768 || baseHeight > 32768 || baseWidth*baseHeight > 64<<20 {
		return invalid("screenshot", "source viewport exceeds the 64-megapixel render budget")
	}
	if crop != nil {
		if crop.Col >= cols || crop.Row >= rows || crop.Width > cols-crop.Col || crop.Height > rows-crop.Row {
			return invalid("region", "outside the viewport")
		}
		cols, rows = crop.Width, crop.Height
	}
	if ruler {
		cols += 4
		rows++
	}
	w := float64(cols) * math.Max(8, math.Floor(fontSize*.62)) * scale
	h := float64(rows) * math.Max(16, math.Floor(fontSize*1.45)) * scale
	if w > 32768 || h > 32768 || w*h > 64<<20 {
		return invalid("screenshot", "exceeds the 64-megapixel render budget")
	}
	return nil
}
