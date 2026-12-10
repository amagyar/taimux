package tmux

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/render"
)

// SendOptions configures interactive keystroke injection and post-send waiting.
type SendOptions struct {
	Session     string
	Keys        []string
	Text        *string
	JobID       string
	Enter       bool
	EnterDelay  time.Duration
	Settle      time.Duration
	WaitFor     string
	WaitForNew  string
	WaitForGone string
	Timeout     time.Duration
	Scrollback  int
	Styles      bool
	MaxBytes    int
}

// WaitOptions configures an intentional pause or synchronization on a session.
type WaitOptions struct {
	Session     string
	For         time.Duration
	Settle      time.Duration
	WaitFor     string
	WaitForNew  string
	WaitForGone string
	Timeout     time.Duration
	Scrollback  int
	Styles      bool
	MaxBytes    int
}

// CaptureOptions configures viewport state inspection and optional pre-capture waiting.
type CaptureOptions struct {
	Session      string
	IncludeANSI  bool
	Settle       time.Duration
	WaitFor      string
	WaitForNew   string
	WaitForGone  string
	BaselineText *string
	Timeout      time.Duration
	Scrollback   int
	Styles       bool
	MaxBytes     int
	Cursor       string
	Region       string
	Trim         bool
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
	Protection        string             `json:"protection,omitempty"`
	Watchers          int                `json:"watchers"`
	PaneDead          bool               `json:"pane_dead,omitempty"`
	ExitCode          *int               `json:"exit_code,omitempty"`

	// Viewport/history & bounded pagination metadata:
	ViewportStartRow int    `json:"viewport_start_row,omitempty"`
	SnapshotID       string `json:"snapshot_id,omitempty"`
	HasMore          bool   `json:"has_more,omitempty"`
	NextCursor       string `json:"next_cursor,omitempty"`
	TextStartRow     int    `json:"text_start_row,omitempty"`
	TextStartCol     int    `json:"text_start_col,omitempty"`
	OmittedRows      int    `json:"omitted_rows,omitempty"`
	OmittedBytes     int64  `json:"omitted_bytes,omitempty"`
	Truncated        bool   `json:"truncated,omitempty"`
}

// ErrWaitTimeout is returned when --settle or --wait-for exceeds --timeout.
var ErrWaitTimeout = errors.New("timed out waiting for terminal viewport condition")

// ErrSessionEnded is the sentinel error returned when an operation targets a dead pane or ended session.
var ErrSessionEnded = errors.New("session ended")

// SessionEndedError provides structured exit details for an ended session/pane.
type SessionEndedError struct {
	Session  string
	ExitCode *int
}

func (e *SessionEndedError) Error() string {
	if e.ExitCode != nil {
		return fmt.Sprintf("session %q ended (exit %d)", e.Session, *e.ExitCode)
	}
	return fmt.Sprintf("session %q ended", e.Session)
}

func (e *SessionEndedError) Unwrap() error { return ErrSessionEnded }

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
	if meta, err := c.queryPaneMetadata(ctx, "="+session+":"); err == nil && meta.paneDead {
		return nil, &SessionEndedError{Session: session, ExitCode: meta.exitCode}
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
	if opts.EnterDelay < 0 {
		return nil, fmt.Errorf("enter_delay must be nonnegative")
	}
	if opts.WaitForGone != "" {
		if _, err := compileMultilineRegex(opts.WaitForGone); err != nil {
			return nil, fmt.Errorf("invalid --wait-for-gone regex %q: %w", opts.WaitForGone, err)
		}
	}
	hasPayload := false
	if opts.Text != nil {
		hasPayload = true
		if stderr, err := c.sendKeys(ctx, session, "-l", "--", *opts.Text); err != nil {
			return nil, fmt.Errorf("tmux literal text failed: %w (%s)", err, stderr)
		}
	} else if len(opts.Keys) > 0 {
		hasPayload = true
		if stderr, err := c.sendKeys(ctx, session, append([]string{"--"}, opts.Keys...)...); err != nil {
			return nil, fmt.Errorf("tmux send-keys failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
	}
	if opts.Enter {
		if hasPayload && opts.EnterDelay > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(opts.EnterDelay):
			}
		}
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
		WaitForGone:  opts.WaitForGone,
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
		deadline := time.Now().Add(opts.For)
		for {
			if meta, err := c.queryPaneMetadata(ctx, "="+session+":"); err == nil {
				if meta.paneDead {
					snap, _ := c.captureSnapshot(ctx, session, true, opts.Scrollback, opts.Styles)
					return snap, &SessionEndedError{Session: session, ExitCode: meta.exitCode}
				}
			} else if !c.HasSession(ctx, session) {
				return nil, &SessionEndedError{Session: session}
			}
			remaining := time.Until(deadline)
			if remaining <= 0 {
				break
			}
			sleepFor := 50 * time.Millisecond
			if remaining < sleepFor {
				sleepFor = remaining
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(sleepFor):
			}
		}
	}

	res, err := c.Capture(ctx, CaptureOptions{
		Session:      session,
		IncludeANSI:  true,
		Settle:       opts.Settle,
		WaitFor:      opts.WaitFor,
		WaitForNew:   opts.WaitForNew,
		WaitForGone:  opts.WaitForGone,
		BaselineText: baselineText,
		Timeout:      opts.Timeout,
		Scrollback:   opts.Scrollback,
		Styles:       opts.Styles,
	})
	if err == nil && res != nil && res.PaneDead {
		return res, &SessionEndedError{Session: session, ExitCode: res.ExitCode}
	}
	return res, err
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

	var gonePattern *regexp.Regexp
	if opts.WaitForGone != "" {
		compiled, err := compileMultilineRegex(opts.WaitForGone)
		if err != nil {
			return nil, fmt.Errorf("invalid --wait-for-gone regex %q: %w", opts.WaitForGone, err)
		}
		gonePattern = compiled
	}

	if opts.Settle <= 0 && pattern == nil && newPattern == nil && gonePattern == nil {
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
			if !c.HasSession(ctx, session) {
				return lastSnap, &SessionEndedError{Session: session}
			}
			return lastSnap, err
		}
		lastSnap = snap
		if snap.PaneDead {
			if opts.IncludeANSI || opts.Styles {
				if fullSnap, err := c.captureSnapshot(ctx, session, true, opts.Scrollback, opts.Styles); err == nil {
					snap = fullSnap
				}
			}
			return snap, &SessionEndedError{Session: session, ExitCode: snap.ExitCode}
		}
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
		goneSatisfied := gonePattern == nil || !gonePattern.MatchString(snap.Text)
		settleSatisfied := opts.Settle <= 0 || (strings.TrimSpace(snap.Text) != "" && time.Since(stableSince) >= opts.Settle)

		if patternMatched && newPatternMatched && goneSatisfied && settleSatisfied {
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

type paneMetadata struct {
	paneID        string
	cols          int
	rows          int
	cursorX       int
	cursorY       int
	cursorVisible bool
	fgCmd         string
	historySize   int
	paneDead      bool
	exitCode      *int
}

func (c *Client) queryPaneMetadata(ctx context.Context, target string) (paneMetadata, error) {
	sep := metadataSeparator()
	metaFormat := strings.Join([]string{
		"#{pane_id}",
		"#{pane_width}",
		"#{pane_height}",
		"#{cursor_x}",
		"#{cursor_y}",
		"#{cursor_flag}",
		"#{pane_current_command}",
		"#{history_size}",
		"#{pane_dead}",
		"#{pane_dead_status}",
	}, sep)
	metaOut, stderr, err := c.run(ctx, false, "display-message", "-p", "-t", target, metaFormat)
	if err != nil {
		return paneMetadata{}, fmt.Errorf("tmux display-message failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	parts := strings.Split(strings.TrimSpace(metaOut), sep)
	if len(parts) < 8 {
		return paneMetadata{}, fmt.Errorf("unexpected tmux pane metadata: %q", strings.TrimSpace(metaOut))
	}
	cols, _ := strconv.Atoi(parts[1])
	rows, _ := strconv.Atoi(parts[2])
	cursorX, _ := strconv.Atoi(parts[3])
	cursorY, _ := strconv.Atoi(parts[4])
	historySize, _ := strconv.Atoi(parts[7])
	var paneDead bool
	var exitCode *int
	if len(parts) >= 10 {
		paneDead, exitCode = parsePaneDead(parts[8], parts[9])
	}
	return paneMetadata{
		paneID:        parts[0],
		cols:          cols,
		rows:          rows,
		cursorX:       cursorX,
		cursorY:       cursorY,
		cursorVisible: parts[5] != "0",
		fgCmd:         parts[6],
		historySize:   historySize,
		paneDead:      paneDead,
		exitCode:      exitCode,
	}, nil
}

func (c *Client) captureSnapshot(ctx context.Context, session string, includeANSI bool, scrollback int, includeStyles bool) (*CaptureResult, error) {
	targetSession := "=" + session + ":"
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		before, err := c.queryPaneMetadata(ctx, targetSession)
		if err != nil {
			return nil, err
		}
		targetPane := before.paneID
		if targetPane == "" {
			targetPane = targetSession
		}

		actualHistory := scrollback
		if actualHistory < 0 {
			actualHistory = 0
		}
		if actualHistory > before.historySize {
			actualHistory = before.historySize
		}

		var (
			viewportANSI string
			selectedText string
			styleSpans   []render.StyleSpan
		)

		if actualHistory == 0 {
			if includeANSI || includeStyles {
				rawANSI, stderr, err := c.run(ctx, false, "capture-pane", "-e", "-p", "-t", targetPane)
				if err != nil {
					return nil, fmt.Errorf("tmux capture-pane -e failed: %w (%s)", err, strings.TrimSpace(stderr))
				}
				viewportANSI = strings.TrimRight(rawANSI, "\n")
				selectedText = strings.TrimRight(render.StripANSI(rawANSI), "\n")
				if includeStyles {
					styleSpans = render.ExtractStyleSpans(viewportANSI, before.cols, before.rows, render.DraculaTheme())
				}
			} else {
				plainOut, stderr, err := c.run(ctx, false, "capture-pane", "-p", "-t", targetPane)
				if err != nil {
					return nil, fmt.Errorf("tmux capture-pane failed: %w (%s)", err, strings.TrimSpace(stderr))
				}
				selectedText = strings.TrimRight(plainOut, "\n")
			}
		} else {
			// Separate viewport ANSI (always pane-relative for screenshots) from
			// selected textual scrollback+viewport.
			if includeANSI {
				rawViewANSI, stderr, err := c.run(ctx, false, "capture-pane", "-e", "-p", "-t", targetPane)
				if err != nil {
					return nil, fmt.Errorf("tmux capture-pane -e failed: %w (%s)", err, strings.TrimSpace(stderr))
				}
				viewportANSI = strings.TrimRight(rawViewANSI, "\n")
			}
			if includeStyles {
				rawHistANSI, stderr, err := c.run(ctx, false, "capture-pane", "-e", "-p", "-t", targetPane, "-S", fmt.Sprintf("-%d", actualHistory))
				if err != nil {
					return nil, fmt.Errorf("tmux capture-pane -e -S failed: %w (%s)", err, strings.TrimSpace(stderr))
				}
				selectedText = strings.TrimRight(render.StripANSI(rawHistANSI), "\n")
				styleSpans = render.ExtractStyleSpans(strings.TrimRight(rawHistANSI, "\n"), before.cols, before.rows+actualHistory, render.DraculaTheme())
			} else {
				plainOut, stderr, err := c.run(ctx, false, "capture-pane", "-p", "-t", targetPane, "-S", fmt.Sprintf("-%d", actualHistory))
				if err != nil {
					return nil, fmt.Errorf("tmux capture-pane -S failed: %w (%s)", err, strings.TrimSpace(stderr))
				}
				selectedText = strings.TrimRight(plainOut, "\n")
			}
		}

		// Verify pane identity and geometry did not change mid-capture.
		after, err := c.queryPaneMetadata(ctx, targetPane)
		if err != nil {
			return nil, err
		}
		if after.paneID != before.paneID || after.cols != before.cols || after.rows != before.rows {
			if attempt+1 < maxAttempts {
				continue
			}
			return nil, fmt.Errorf("pane geometry changed during capture (%dx%d -> %dx%d)", before.cols, before.rows, after.cols, after.rows)
		}

		return &CaptureResult{
			Session:           session,
			Cols:              before.cols,
			Rows:              before.rows,
			CursorX:           before.cursorX,
			CursorY:           before.cursorY,
			CursorVisible:     before.cursorVisible,
			ForegroundCommand: before.fgCmd,
			Text:              selectedText,
			ANSI:              viewportANSI,
			Styles:            styleSpans,
			ViewportStartRow:  actualHistory,
			PaneDead:          after.paneDead,
			ExitCode:          after.exitCode,
		}, nil
	}
	return nil, fmt.Errorf("capture failed after %d retries", maxAttempts)
}

func compileMultilineRegex(expr string) (*regexp.Regexp, error) {
	if !strings.HasPrefix(expr, "(?m)") {
		expr = "(?m)" + expr
	}
	return regexp.Compile(expr)
}
