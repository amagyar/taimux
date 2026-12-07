package tmux

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MouseAction identifies the type of SGR 1006 mouse interaction to perform.
type MouseAction string

const (
	MouseActionClick       MouseAction = "click"
	MouseActionDoubleClick MouseAction = "double_click"
	MouseActionDrag        MouseAction = "drag"
	MouseActionScroll      MouseAction = "scroll"
)

// MouseButton identifies the mouse button for click, double_click, and drag actions.
type MouseButton string

const (
	MouseButtonLeft   MouseButton = "left"
	MouseButtonMiddle MouseButton = "middle"
	MouseButtonRight  MouseButton = "right"
)

// ScrollDirection identifies the mouse wheel scroll direction.
type ScrollDirection string

const (
	ScrollUp   ScrollDirection = "up"
	ScrollDown ScrollDirection = "down"
)

// MouseOptions configures an SGR 1006 coordinate-based mouse action and post-action waiting.
type MouseOptions struct {
	Session         string
	JobID           string
	Action          MouseAction
	Button          MouseButton
	Col             int
	Row             int
	Match           string
	MatchIndex      int
	OffsetCol       int
	OffsetRow       int
	ToCol           int
	ToRow           int
	ScrollDirection ScrollDirection
	ScrollLines     int
	Settle          time.Duration
	WaitFor         string
	WaitForNew      string
	WaitForGone     string
	Timeout         time.Duration
	Scrollback      int
	Styles          bool
	MaxBytes        int
}

// ResolveMatchCoords finds the matchIndex-th (0-based) regex match in viewportText
// and returns its 0-based terminal cell (col, row) adjusted by (offsetCol, offsetRow).
func ResolveMatchCoords(viewportText, pattern string, matchIndex, offsetCol, offsetRow int) (int, int, error) {
	if strings.TrimSpace(pattern) == "" {
		return 0, 0, fmt.Errorf("match pattern cannot be empty")
	}
	if matchIndex < 0 {
		return 0, 0, fmt.Errorf("match_index must be nonnegative")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid match regex %q: %w", pattern, err)
	}
	lines := strings.Split(viewportText, "\n")
	seen := 0
	for row, line := range lines {
		matches := re.FindAllStringIndex(line, -1)
		for _, loc := range matches {
			if seen == matchIndex {
				col := DisplayWidth(line[:loc[0]]) + offsetCol
				return col, row + offsetRow, nil
			}
			seen++
		}
	}
	return 0, 0, fmt.Errorf("match %q (index %d) not found in visible viewport", pattern, matchIndex)
}

// ValidateMouseBounds verifies that 0-based (Col, Row) and optional drag destination
// coordinates fall within the session's active (cols, rows) viewport dimensions.
func ValidateMouseBounds(opts MouseOptions, cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("invalid session viewport dimensions %dx%d", cols, rows)
	}
	if opts.Col < 0 || opts.Col >= cols || opts.Row < 0 || opts.Row >= rows {
		return fmt.Errorf("mouse coordinates (%d, %d) are outside the %dx%d viewport bounds (valid cols: 0..%d, rows: 0..%d)",
			opts.Col, opts.Row, cols, rows, cols-1, rows-1)
	}
	if opts.Action == MouseActionDrag {
		if opts.ToCol < 0 || opts.ToCol >= cols || opts.ToRow < 0 || opts.ToRow >= rows {
			return fmt.Errorf("drag destination coordinates (%d, %d) are outside the %dx%d viewport bounds (valid cols: 0..%d, rows: 0..%d)",
				opts.ToCol, opts.ToRow, cols, rows, cols-1, rows-1)
		}
	}
	return nil
}

// FormatSGRMouseSequences encodes 0-based ruler coordinates into 1-based SGR 1006
// CSI mouse escape sequences (\x1b[<Cb;Cx;CyM for press/motion/wheel, \x1b[<Cb;Cx;Cym for release).
func FormatSGRMouseSequences(opts MouseOptions) ([]string, error) {
	if opts.ScrollLines < 0 || opts.ScrollLines > 1000 {
		return nil, fmt.Errorf("scroll_lines must be between 0 and 1000")
	}
	if opts.Col < 0 || opts.Row < 0 {
		return nil, fmt.Errorf("mouse coordinates (%d, %d) must be non-negative", opts.Col, opts.Row)
	}

	action := opts.Action
	if action == "" {
		action = MouseActionClick
	}

	cx := opts.Col + 1
	cy := opts.Row + 1

	switch action {
	case MouseActionClick, MouseActionDoubleClick:
		cb, err := sgrButtonCode(opts.Button)
		if err != nil {
			return nil, err
		}
		clickSeq := fmt.Sprintf("\x1b[<%d;%d;%dM\x1b[<%d;%d;%dm", cb, cx, cy, cb, cx, cy)
		if action == MouseActionDoubleClick {
			return []string{clickSeq, clickSeq}, nil
		}
		return []string{clickSeq}, nil

	case MouseActionDrag:
		if opts.ToCol < 0 || opts.ToRow < 0 {
			return nil, fmt.Errorf("drag destination coordinates (%d, %d) must be non-negative", opts.ToCol, opts.ToRow)
		}
		cb, err := sgrButtonCode(opts.Button)
		if err != nil {
			return nil, err
		}
		tx := opts.ToCol + 1
		ty := opts.ToRow + 1
		pressSeq := fmt.Sprintf("\x1b[<%d;%d;%dM", cb, cx, cy)
		motionSeq := fmt.Sprintf("\x1b[<%d;%d;%dM", cb+32, tx, ty)
		releaseSeq := fmt.Sprintf("\x1b[<%d;%d;%dm", cb, tx, ty)
		return []string{pressSeq, motionSeq, releaseSeq}, nil

	case MouseActionScroll:
		var scrollCb int
		switch ScrollDirection(strings.ToLower(strings.TrimSpace(string(opts.ScrollDirection)))) {
		case ScrollUp:
			scrollCb = 64
		case ScrollDown:
			scrollCb = 65
		default:
			return nil, fmt.Errorf("unsupported scroll direction %q (expected \"up\" or \"down\")", opts.ScrollDirection)
		}
		lines := opts.ScrollLines
		if lines <= 0 {
			lines = 3
		}
		seqs := make([]string, lines)
		wheelSeq := fmt.Sprintf("\x1b[<%d;%d;%dM", scrollCb, cx, cy)
		for i := 0; i < lines; i++ {
			seqs[i] = wheelSeq
		}
		return seqs, nil

	default:
		return nil, fmt.Errorf("unsupported mouse action %q (expected click, double_click, drag, or scroll)", action)
	}
}

func sgrButtonCode(btn MouseButton) (int, error) {
	switch MouseButton(strings.ToLower(strings.TrimSpace(string(btn)))) {
	case "", MouseButtonLeft:
		return 0, nil
	case MouseButtonMiddle:
		return 1, nil
	case MouseButtonRight:
		return 2, nil
	default:
		return 0, fmt.Errorf("unsupported mouse button %q (expected \"left\", \"middle\", or \"right\")", btn)
	}
}

// Mouse validates 0-based (Col, Row) coordinates against the session's viewport dimensions,
// injects 1-based SGR 1006 mouse escape sequences via `tmux send-keys -l`, and optionally
// waits for the viewport to settle (--settle) or match a regular expression (--wait-for).
func (c *Client) Mouse(ctx context.Context, opts MouseOptions) (*CaptureResult, error) {
	if !c.bound {
		b, err := c.sessionClient(ctx, opts.Session)
		if err != nil {
			return nil, err
		}
		return b.Mouse(ctx, opts)
	}
	session := strings.TrimSpace(opts.Session)
	if session == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if !c.HasSession(ctx, session) {
		return nil, fmt.Errorf("session %q does not exist", session)
	}

	if opts.Action == "" {
		opts.Action = MouseActionClick
	}

	if opts.WaitForGone != "" {
		if _, err := compileMultilineRegex(opts.WaitForGone); err != nil {
			return nil, fmt.Errorf("invalid --wait-for-gone regex %q: %w", opts.WaitForGone, err)
		}
	}

	targetPane := "=" + session + ":"
	sep := metadataSeparator()
	dimFormat := strings.Join([]string{"#{window_width}", "#{window_height}", "#{pane_dead}", "#{pane_dead_status}"}, sep)
	dimOut, stderr, err := c.run(ctx, false, "display-message", "-p", "-t", targetPane, dimFormat)
	if err != nil {
		return nil, fmt.Errorf("tmux display-message failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	parts := strings.Split(strings.TrimSpace(dimOut), sep)
	if len(parts) < 2 {
		return nil, fmt.Errorf("unexpected tmux window dimension output %q", dimOut)
	}
	if len(parts) >= 4 {
		if paneDead, exitCode := parsePaneDead(parts[2], parts[3]); paneDead {
			return nil, &SessionEndedError{Session: session, ExitCode: exitCode}
		}
	}
	cols, _ := strconv.Atoi(parts[0])
	rows, _ := strconv.Atoi(parts[1])

	if opts.Match != "" {
		snap, err := c.captureSnapshot(ctx, session, false, 0, false)
		if err != nil {
			return nil, err
		}
		col, row, err := ResolveMatchCoords(snap.Text, opts.Match, opts.MatchIndex, opts.OffsetCol, opts.OffsetRow)
		if err != nil {
			return nil, err
		}
		opts.Col = col
		opts.Row = row
	}

	if err := ValidateMouseBounds(opts, cols, rows); err != nil {
		return nil, err
	}

	seqs, err := FormatSGRMouseSequences(opts)
	if err != nil {
		return nil, err
	}

	var baselineText *string
	if opts.WaitForNew != "" {
		if baseSnap, err := c.captureSnapshot(ctx, session, false, opts.Scrollback, false); err == nil {
			bt := baseSnap.Text
			baselineText = &bt
		}
	}

	for i, seq := range seqs {
		if i > 0 && (opts.Action == MouseActionDoubleClick || opts.Action == MouseActionDrag) {
			time.Sleep(25 * time.Millisecond)
		}
		if stderr, err := c.sendKeys(ctx, session, "-l", seq); err != nil {
			return nil, fmt.Errorf("tmux send-keys mouse sequence failed: %w (%s)", err, strings.TrimSpace(stderr))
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
