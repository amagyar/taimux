package tmux

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SendOptions configures interactive keystroke injection and post-send waiting.
type SendOptions struct {
	Session string
	Keys    []string
	Enter   bool
	Settle  time.Duration
	WaitFor string
	Timeout time.Duration
}

// CaptureOptions configures viewport state inspection and optional pre-capture waiting.
type CaptureOptions struct {
	Session     string
	IncludeANSI bool
	Settle      time.Duration
	WaitFor     string
	Timeout     time.Duration
}

// CaptureResult represents the structured state of a session's active pane.
type CaptureResult struct {
	Session           string `json:"session"`
	Cols              int    `json:"cols"`
	Rows              int    `json:"rows"`
	CursorX           int    `json:"cursor_x"`
	CursorY           int    `json:"cursor_y"`
	CursorVisible     bool   `json:"cursor_visible"`
	ForegroundCommand string `json:"foreground_command"`
	Text              string `json:"text"`
	ANSI              string `json:"-"`
	ScreenshotPath    string `json:"screenshot_path,omitempty"`
}

// ErrWaitTimeout is returned when --settle or --wait-for exceeds --timeout.
var ErrWaitTimeout = errors.New("timed out waiting for terminal viewport condition")

// Send dispatches keystrokes to the target session's active pane and optionally waits
// for the viewport to settle (--settle) or match a regular expression (--wait-for).
func (c *Client) Send(ctx context.Context, opts SendOptions) (*CaptureResult, error) {
	session := strings.TrimSpace(opts.Session)
	if session == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if !c.HasSession(ctx, session) {
		return nil, fmt.Errorf("session %q does not exist", session)
	}

	targetPane := "=" + session + ":"
	if len(opts.Keys) > 0 {
		args := append([]string{"send-keys", "-t", targetPane}, opts.Keys...)
		if _, stderr, err := c.run(ctx, false, args...); err != nil {
			return nil, fmt.Errorf("tmux send-keys failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
	}
	if opts.Enter {
		if _, stderr, err := c.run(ctx, false, "send-keys", "-t", targetPane, "Enter"); err != nil {
			return nil, fmt.Errorf("tmux send-keys Enter failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
	}

	return c.Capture(ctx, CaptureOptions{
		Session:     session,
		IncludeANSI: true,
		Settle:      opts.Settle,
		WaitFor:     opts.WaitFor,
		Timeout:     opts.Timeout,
	})
}

// Capture inspects the current visible viewport of a session, optionally waiting for
// --settle stability or --wait-for regex matching first.
func (c *Client) Capture(ctx context.Context, opts CaptureOptions) (*CaptureResult, error) {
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

	if opts.Settle <= 0 && pattern == nil {
		return c.captureSnapshot(ctx, session, opts.IncludeANSI)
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
		snap, err := c.captureSnapshot(ctx, session, false)
		if err != nil {
			return nil, err
		}
		lastSnap = snap
		digest := fmt.Sprintf("%d:%d:%s", snap.CursorX, snap.CursorY, snap.Text)

		if lastDigest == "" || digest != lastDigest {
			lastDigest = digest
			stableSince = time.Now()
		}

		patternMatched := pattern == nil || pattern.MatchString(snap.Text)
		settleSatisfied := opts.Settle <= 0 || time.Since(stableSince) >= opts.Settle

		if patternMatched && settleSatisfied {
			if opts.IncludeANSI {
				return c.captureSnapshot(ctx, session, true)
			}
			return snap, nil
		}

		if time.Now().After(deadline) {
			if opts.IncludeANSI && lastSnap != nil {
				if fullSnap, err := c.captureSnapshot(ctx, session, true); err == nil {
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

func (c *Client) captureSnapshot(ctx context.Context, session string, includeANSI bool) (*CaptureResult, error) {
	targetPane := "=" + session + ":"
	metaFormat := "#{window_width}\t#{window_height}\t#{cursor_x}\t#{cursor_y}\t#{cursor_flag}\t#{pane_current_command}"
	metaOut, stderr, err := c.run(ctx, false, "display-message", "-p", "-t", targetPane, metaFormat)
	if err != nil {
		return nil, fmt.Errorf("tmux display-message failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	parts := strings.Split(strings.TrimSpace(metaOut), "\t")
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

	plainOut, stderr, err := c.run(ctx, false, "capture-pane", "-p", "-t", targetPane)
	if err != nil {
		return nil, fmt.Errorf("tmux capture-pane failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	text := strings.TrimRight(plainOut, "\n")

	var ansiOut string
	if includeANSI {
		rawANSI, stderr, err := c.run(ctx, false, "capture-pane", "-e", "-p", "-t", targetPane)
		if err != nil {
			return nil, fmt.Errorf("tmux capture-pane -e failed: %w (%s)", err, strings.TrimSpace(stderr))
		}
		ansiOut = strings.TrimRight(rawANSI, "\n")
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
	}, nil
}

func compileMultilineRegex(expr string) (*regexp.Regexp, error) {
	if !strings.HasPrefix(expr, "(?m)") {
		expr = "(?m)" + expr
	}
	return regexp.Compile(expr)
}
