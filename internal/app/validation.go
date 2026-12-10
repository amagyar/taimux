package app

import (
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/amagyar/taimux/internal/render"
)

func validateObservation(waitFor, waitForNew, waitForGone string, settle, timeout time.Duration, scrollback int) error {
	for field, expr := range map[string]string{"wait_for": waitFor, "wait_for_new": waitForNew, "wait_for_gone": waitForGone} {
		if expr != "" {
			if _, err := regexp.Compile("(?m)" + expr); err != nil {
				return invalid(field, err.Error())
			}
		}
	}
	if settle < 0 {
		return invalid("settle", "must be nonnegative")
	}
	if settle > 24*time.Hour {
		return invalid("settle", "must not exceed 24 hours")
	}
	if timeout < 0 {
		return invalid("timeout", "must be nonnegative")
	}
	if timeout > 24*time.Hour {
		return invalid("timeout", "must not exceed 24 hours")
	}
	if scrollback < 0 || scrollback > render.MaxScrollback {
		return invalid("scrollback", fmt.Sprintf("must be between 0 and %d", render.MaxScrollback))
	}
	return nil
}

// ValidateEnterDelay validates --enter-delay / enter_delay on send.
func ValidateEnterDelay(delay time.Duration) error {
	if delay < 0 {
		return invalid("enter_delay", "must be nonnegative")
	}
	if delay > 24*time.Hour {
		return invalid("enter_delay", "must not exceed 24 hours")
	}
	return nil
}

// ValidateMaxBytes validates the per-page capture byte budget (0 means default 64 KiB).
func ValidateMaxBytes(maxBytes int) error {
	if maxBytes < 0 || maxBytes > MaxCaptureMaxBytes {
		return invalid("max_bytes", fmt.Sprintf("must be between 1 and %d", MaxCaptureMaxBytes))
	}
	return nil
}

// ValidateContinuation rejects ambiguous continuation requests that also supply new
// capture selectors (scrollback, wait/settle, styles, trim, region, or screenshot).
func ValidateContinuation(cursor string, scrollback int, waitFor, waitForNew, waitForGone string, settle time.Duration, styles bool, trim bool, region string, hasScreenshot bool) error {
	if cursor == "" {
		return nil
	}
	if scrollback != 0 {
		return invalid("cursor", "cannot be combined with scrollback; only max_bytes and format may vary on continuation")
	}
	if waitFor != "" || waitForNew != "" || waitForGone != "" || settle != 0 {
		return invalid("cursor", "cannot be combined with wait_for, wait_for_new, wait_for_gone, or settle")
	}
	if styles {
		return invalid("cursor", "cannot be combined with styles; continuation inherits the original snapshot's styles")
	}
	if trim {
		return invalid("cursor", "cannot be combined with trim; continuation inherits the original snapshot")
	}
	if region != "" {
		return invalid("cursor", "cannot be combined with region; continuation inherits the original snapshot")
	}
	if hasScreenshot {
		return invalid("cursor", "cannot be combined with screenshot")
	}
	return nil
}

// ValidateScreenshot runs before a terminal action or image allocation, delegating
// to render.ValidateRasterOptions so CLI, MCP, recorder, and standalone rendering
// enforce identical limits (scale [0.25,4], font_size [6,48], crop containment, 16M pixels).
func ValidateScreenshot(region string, scale, fontSize float64, cols, rows int, ruler bool) error {
	crop, err := render.ParseCropRegion(region)
	if err != nil {
		return invalid("region", err.Error())
	}
	err = render.ValidateRasterOptions(render.RasterOptions{
		Cols:     cols,
		Rows:     rows,
		Ruler:    ruler,
		Region:   crop,
		Scale:    scale,
		FontSize: fontSize,
	})
	if err != nil {
		var valErr *render.ValidationError
		if errors.As(err, &valErr) {
			return invalid(valErr.Field, valErr.Message)
		}
		return invalid("screenshot", err.Error())
	}
	return nil
}
