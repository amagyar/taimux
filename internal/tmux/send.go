package tmux

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/adev/taimux/internal/render"
)

// SendOptions configures interactive keystroke injection and post-send waiting.
type SendOptions struct {
	Session    string
	Keys       []string
	Text       *string
	JobID      string
	Enter      bool
	Settle     time.Duration
	WaitFor    string
	WaitForNew string
	Timeout    time.Duration
	Scrollback int
	Styles     bool
}

// WaitOptions configures an intentional pause or synchronization on a session.
type WaitOptions struct {
	Session    string
	For        time.Duration
	Settle     time.Duration
	WaitFor    string
	WaitForNew string
	Timeout    time.Duration
	Scrollback int
	Styles     bool
}

// CaptureOptions configures viewport state inspection and optional pre-capture waiting.
type CaptureOptions struct {
	Session      string
	IncludeANSI  bool
	Settle       time.Duration
	WaitFor      string
	WaitForNew   string
	BaselineText *string
	Timeout      time.Duration
	Scrollback   int
	Styles       bool
}

// CaptureResult represents the structured state of a session's active pane.
type CaptureResult struct {
	Session           string             `json:"session"`
	Cols              int                `json:"cols"`
	Rows              int                `json:"rows"`
	CursorX           int                `json:"cursor_x"`
	CursorY           int                `json:"cursor_y"`
	CursorVisible     bool               `json:"cursor_visible"`
	ForegroundCommand string             `json:"foreground_command"`
	Text              string             `json:"text"`
	ANSI              string             `json:"-"`
	Styles            []render.StyleSpan `json:"styles,omitempty"`
	ScreenshotPath    string             `json:"screenshot_path,omitempty"`
	ScreenshotWidth   int                `json:"screenshot_width,omitempty"`
	ScreenshotHeight  int                `json:"screenshot_height,omitempty"`
	RecordingError    string             `json:"recording_error,omitempty"`
}

// ErrWaitTimeout is returned when --settle or --wait-for exceeds --timeout.
var ErrWaitTimeout = errors.New("timed out waiting for terminal viewport condition")

// Send dispatches keystrokes to the target session's active pane and optionally waits
// for the viewport to settle (--settle) or match a regular expression (--wait-for / --wait-for-new).
func (c *Client) Send(ctx context.Context, opts SendOptions) (*CaptureResult, error) {
	if !c.bound {
		b, err := c.sessionClient(ctx, opts.Session)
		if err != nil {
			return nil, err
		}
		return b.Send(ctx, opts)
	}
	session := strings.TrimSpace(opts.Session)
	if session == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if !c.HasSession(ctx, session) {
		return nil, fmt.Errorf("session %q does not exist", session)
	}

	var baselineText *string
	if opts.WaitForNew != "" {
		if baseSnap, err := c.captureSnapshot(ctx, session, false, opts.Scrollback, false); err == nil {
			bt := baseSnap.Text
			baselineText = &bt
		}
	}

	if opts.Text != nil && len(opts.Keys) > 0 {
		return nil, fmt.Errorf("text and keys are mutually exclusive")
	}
	if opts.Text != nil {
		if stderr, err := c.sendKeys(ctx, session, "-l", "--", *opts.Text); err != nil {
			return nil, fmt.Errorf("tmux literal text failed: %w (%s)", err, stderr)
		}
	} else if len(opts.Keys) > 0 {
		if stderr, err := c.sendKeys(ctx, session, append([]string{"--"}, opts.Keys...)...); err != nil {
			return nil, fmt.Errorf("tmux send-keys failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
	}
	if opts.Enter {
		if stderr, err := c.sendKeys(ctx, session, "Enter"); err != nil {
			return nil, fmt.Errorf("tmux send-keys Enter failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
	}

	return c.Capture(ctx, CaptureOptions{
		Session:      session,
		IncludeANSI:  true,
		Settle:       opts.Settle,
		WaitFor:      opts.WaitFor,
		WaitForNew:   opts.WaitForNew,
		BaselineText: baselineText,
		Timeout:      opts.Timeout,
		Scrollback:   opts.Scrollback,
		Styles:       opts.Styles,
	})
}

// Wait pauses for opts.For (if > 0) and then waits for any configured --settle,
// --wait-for, or --wait-for-new conditions before returning the captured viewport.
func (c *Client) Wait(ctx context.Context, opts WaitOptions) (*CaptureResult, error) {
	if !c.bound {
		b, err := c.sessionClient(ctx, opts.Session)
		if err != nil {
			return nil, err
		}
		return b.Wait(ctx, opts)
	}
	session := strings.TrimSpace(opts.Session)
	if session == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if !c.HasSession(ctx, session) {
		return nil, fmt.Errorf("session %q does not exist", session)
	}

	var baselineText *string
	if opts.WaitForNew != "" {
		if baseSnap, err := c.captureSnapshot(ctx, session, false, opts.Scrollback, false); err == nil {
			bt := baseSnap.Text
			baselineText = &bt
		}
	}

	if opts.For > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(opts.For):
		}
	}

	return c.Capture(ctx, CaptureOptions{
		Session:      session,
		IncludeANSI:  true,
		Settle:       opts.Settle,
		WaitFor:      opts.WaitFor,
		WaitForNew:   opts.WaitForNew,
		BaselineText: baselineText,
		Timeout:      opts.Timeout,
		Scrollback:   opts.Scrollback,
		Styles:       opts.Styles,
	})
}

// Capture inspects the current visible viewport of a session, optionally waiting for
// --settle stability or --wait-for / --wait-for-new regex matching first.
func (c *Client) Capture(ctx context.Context, opts CaptureOptions) (*CaptureResult, error) {
	if !c.bound {
		b, err := c.sessionClient(ctx, opts.Session)
		if err != nil {
			return nil, err
		}
		return b.Capture(ctx, opts)
	}
	session := strings.TrimSpace(opts.Session)
	if session == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if !c.HasSession(ctx, session) {
		return nil, fmt.Errorf("session %q does not exist", session)
	}

	var pattern *regexp.Regexp
	if opts.WaitFor != "" {
		compiled, err := compileMultilineRegex(opts.WaitFor)
		if err != nil {
			return nil, fmt.Errorf("invalid --wait-for regex %q: %w", opts.WaitFor, err)
		}
		pattern = compiled
	}

	var newPattern *regexp.Regexp
	var baselineText string
	var baselineCount int
	if opts.WaitForNew != "" {
		compiled, err := compileMultilineRegex(opts.WaitForNew)
		if err != nil {
			return nil, fmt.Errorf("invalid --wait-for-new regex %q: %w", opts.WaitForNew, err)
		}
		newPattern = compiled
		if opts.BaselineText != nil {
			baselineText = *opts.BaselineText
		} else if baseSnap, err := c.captureSnapshot(ctx, session, false, opts.Scrollback, false); err == nil {
			baselineText = baseSnap.Text
		}
		baselineCount = len(newPattern.FindAllStringIndex(baselineText, -1))
	}

	if opts.Settle <= 0 && pattern == nil && newPattern == nil {
		return c.captureSnapshot(ctx, session, opts.IncludeANSI || opts.Styles, opts.Scrollback, opts.Styles)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if opts.Settle > 0 && timeout < opts.Settle*2 {
		timeout = opts.Settle * 3
	}

	deadline := time.Now().Add(timeout)
	pollInterval := 25 * time.Millisecond

	// Give the target process a brief initial scheduling slice to react to sent keys.
	time.Sleep(pollInterval)

	var (
		lastDigest  string
		stableSince time.Time
		lastSnap    *CaptureResult
	)

	for {
		snap, err := c.captureSnapshot(ctx, session, false, opts.Scrollback, false)
		if err != nil {
			return nil, err
		}
		lastSnap = snap
		digest := fmt.Sprintf("%d:%d:%s", snap.CursorX, snap.CursorY, snap.Text)

		// Do not count settle stability while the viewport is completely blank (e.g. during slow TUI startup).
		if strings.TrimSpace(snap.Text) == "" {
			lastDigest = ""
			stableSince = time.Now()
		} else if lastDigest == "" || digest != lastDigest {
			lastDigest = digest
			stableSince = time.Now()
		}

		patternMatched := pattern == nil || pattern.MatchString(snap.Text)
		newPatternMatched := newPattern == nil || hasNewRegexMatch(newPattern, baselineText, baselineCount, snap.Text)
		settleSatisfied := opts.Settle <= 0 || (strings.TrimSpace(snap.Text) != "" && time.Since(stableSince) >= opts.Settle)

		if patternMatched && newPatternMatched && settleSatisfied {
			if opts.IncludeANSI || opts.Styles {
				return c.captureSnapshot(ctx, session, true, opts.Scrollback, opts.Styles)
			}
			return snap, nil
		}

		if time.Now().After(deadline) {
			if (opts.IncludeANSI || opts.Styles) && lastSnap != nil {
				if fullSnap, err := c.captureSnapshot(ctx, session, true, opts.Scrollback, opts.Styles); err == nil {
					lastSnap = fullSnap
				}
			}
			return lastSnap, fmt.Errorf("%w (timeout=%s)", ErrWaitTimeout, timeout)
		}

		select {
		case <-ctx.Done():
			return lastSnap, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func hasNewRegexMatch(re *regexp.Regexp, baselineText string, baselineCount int, currentText string) bool {
	if currentText == baselineText {
		return false
	}
	matches := re.FindAllStringIndex(currentText, -1)
	if len(matches) == 0 {
		return false
	}
	if len(matches) > baselineCount {
		return true
	}
	// If match count is equal (e.g. viewport scrolled or updated in place), check whether the
	// text up to and including the last match differs from the baseline.
	lastMatchEnd := matches[len(matches)-1][1]
	baseMatches := re.FindAllStringIndex(baselineText, -1)
	if len(baseMatches) == 0 {
		return true
	}
	baseLastEnd := baseMatches[len(baseMatches)-1][1]
	return currentText[:lastMatchEnd] != baselineText[:baseLastEnd]
}

func (c *Client) captureSnapshot(ctx context.Context, session string, includeANSI bool, scrollback int, includeStyles bool) (*CaptureResult, error) {
	targetPane := "=" + session + ":"
	sep := metadataSeparator()
	metaFormat := strings.Join([]string{"#{window_width}", "#{window_height}", "#{cursor_x}", "#{cursor_y}", "#{cursor_flag}", "#{pane_current_command}"}, sep)
	metaOut, stderr, err := c.run(ctx, false, "display-message", "-p", "-t", targetPane, metaFormat)
	if err != nil {
		return nil, fmt.Errorf("tmux display-message failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	parts := strings.Split(strings.TrimSpace(metaOut), sep)
	var (
		cols, rows       int
		cursorX, cursorY int
		cursorVisible    = true
		fgCmd            string
	)
	if len(parts) >= 6 {
		cols, _ = strconv.Atoi(parts[0])
		rows, _ = strconv.Atoi(parts[1])
		cursorX, _ = strconv.Atoi(parts[2])
		cursorY, _ = strconv.Atoi(parts[3])
		cursorVisible = parts[4] != "0"
		fgCmd = parts[5]
	}

	plainArgs := []string{"capture-pane", "-p", "-t", targetPane}
	if scrollback > 0 {
		plainArgs = append(plainArgs, "-S", fmt.Sprintf("-%d", scrollback))
	}
	plainOut, stderr, err := c.run(ctx, false, plainArgs...)
	if err != nil {
		return nil, fmt.Errorf("tmux capture-pane failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	text := strings.TrimRight(plainOut, "\n")

	var ansiOut string
	var styleSpans []render.StyleSpan
	if includeANSI || includeStyles {
		ansiArgs := []string{"capture-pane", "-e", "-p", "-t", targetPane}
		if scrollback > 0 {
			ansiArgs = append(ansiArgs, "-S", fmt.Sprintf("-%d", scrollback))
		}
		rawANSI, stderr, err := c.run(ctx, false, ansiArgs...)
		if err != nil {
			return nil, fmt.Errorf("tmux capture-pane -e failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
		ansiOut = strings.TrimRight(rawANSI, "\n")
		if includeStyles {
			styleSpans = render.ExtractStyleSpans(ansiOut, cols, rows+scrollback, render.DraculaTheme())
		}
	}

	return &CaptureResult{
		Session:           session,
		Cols:              cols,
		Rows:              rows,
		CursorX:           cursorX,
		CursorY:           cursorY,
		CursorVisible:     cursorVisible,
		ForegroundCommand: fgCmd,
		Text:              text,
		ANSI:              ansiOut,
		Styles:            styleSpans,
	}, nil
}

func compileMultilineRegex(expr string) (*regexp.Regexp, error) {
	if !strings.HasPrefix(expr, "(?m)") {
		expr = "(?m)" + expr
	}
	return regexp.Compile(expr)
}
