package tmux

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFormatSGRMouseSequences(t *testing.T) {
	tests := []struct {
		name    string
		opts    MouseOptions
		want    []string
		wantErr bool
	}{
		{
			name: "left click at (24, 8)",
			opts: MouseOptions{
				Action: MouseActionClick,
				Button: MouseButtonLeft,
				Col:    24,
				Row:    8,
			},
			want: []string{"\x1b[<0;25;9M\x1b[<0;25;9m"},
		},
		{
			name: "middle click at (0, 0)",
			opts: MouseOptions{
				Action: MouseActionClick,
				Button: MouseButtonMiddle,
				Col:    0,
				Row:    0,
			},
			want: []string{"\x1b[<1;1;1M\x1b[<1;1;1m"},
		},
		{
			name: "right click at (119, 35)",
			opts: MouseOptions{
				Action: MouseActionClick,
				Button: MouseButtonRight,
				Col:    119,
				Row:    35,
			},
			want: []string{"\x1b[<2;120;36M\x1b[<2;120;36m"},
		},
		{
			name: "double click at (10, 4)",
			opts: MouseOptions{
				Action: MouseActionDoubleClick,
				Button: MouseButtonLeft,
				Col:    10,
				Row:    4,
			},
			want: []string{
				"\x1b[<0;11;5M\x1b[<0;11;5m",
				"\x1b[<0;11;5M\x1b[<0;11;5m",
			},
		},
		{
			name: "drag from (10, 5) to (30, 5)",
			opts: MouseOptions{
				Action: MouseActionDrag,
				Button: MouseButtonLeft,
				Col:    10,
				Row:    5,
				ToCol:  30,
				ToRow:  5,
			},
			want: []string{
				"\x1b[<0;11;6M",
				"\x1b[<32;31;6M",
				"\x1b[<0;31;6m",
			},
		},
		{
			name: "scroll down 2 lines at (15, 10)",
			opts: MouseOptions{
				Action:          MouseActionScroll,
				Col:             15,
				Row:             10,
				ScrollDirection: ScrollDown,
				ScrollLines:     2,
			},
			want: []string{
				"\x1b[<65;16;11M",
				"\x1b[<65;16;11M",
			},
		},
		{
			name: "scroll up default 3 lines at (5, 2)",
			opts: MouseOptions{
				Action:          MouseActionScroll,
				Col:             5,
				Row:             2,
				ScrollDirection: ScrollUp,
			},
			want: []string{
				"\x1b[<64;6;3M",
				"\x1b[<64;6;3M",
				"\x1b[<64;6;3M",
			},
		},
		{
			name: "negative coordinates rejected",
			opts: MouseOptions{
				Action: MouseActionClick,
				Col:    -1,
				Row:    5,
			},
			wantErr: true,
		},
		{
			name: "invalid button rejected",
			opts: MouseOptions{
				Action: MouseActionClick,
				Button: "thumb",
				Col:    1,
				Row:    1,
			},
			wantErr: true,
		},
		{
			name: "invalid scroll direction rejected",
			opts: MouseOptions{
				Action:          MouseActionScroll,
				Col:             1,
				Row:             1,
				ScrollDirection: "left",
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FormatSGRMouseSequences(tc.opts)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (seqs=%q)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("FormatSGRMouseSequences failed: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateMouseBounds(t *testing.T) {
	if err := ValidateMouseBounds(MouseOptions{Action: MouseActionClick, Col: 0, Row: 0}, 120, 36); err != nil {
		t.Fatalf("expected (0, 0) to be valid: %v", err)
	}
	if err := ValidateMouseBounds(MouseOptions{Action: MouseActionClick, Col: 119, Row: 35}, 120, 36); err != nil {
		t.Fatalf("expected (119, 35) to be valid: %v", err)
	}

	err := ValidateMouseBounds(MouseOptions{Action: MouseActionClick, Col: 150, Row: 40}, 120, 36)
	if err == nil || !strings.Contains(err.Error(), "(150, 40)") || !strings.Contains(err.Error(), "120x36") {
		t.Fatalf("expected out-of-bounds error mentioning (150, 40) and 120x36, got: %v", err)
	}

	dragErr := ValidateMouseBounds(MouseOptions{
		Action: MouseActionDrag,
		Col:    10,
		Row:    5,
		ToCol:  120,
		ToRow:  5,
	}, 120, 36)
	if dragErr == nil || !strings.Contains(dragErr.Error(), "(120, 5)") {
		t.Fatalf("expected drag destination out-of-bounds error, got: %v", dragErr)
	}
}

func TestClientMouseLiveSession(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-mouse-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	// Start a session in non-canonical mode with unbuffered `cat -u -v` so raw CSI sequences (\x1b -> ^[) are echoed immediately.
	_, err = client.Start(ctx, StartOptions{
		Name:    "ui",
		Cols:    120,
		Rows:    36,
		Command: []string{"/bin/sh", "-c", "stty -icanon -echo min 1 time 0; printf 'MOUSE_LISTENER_READY\\n'; cat -u -v"},
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := client.Capture(ctx, CaptureOptions{
		Session: "ui",
		WaitFor: "MOUSE_LISTENER_READY",
		Timeout: 3 * time.Second,
	}); err != nil {
		t.Fatalf("failed waiting for MOUSE_LISTENER_READY: %v", err)
	}

	// 1. Out-of-bounds coordinates are rejected before sending
	_, err = client.Mouse(ctx, MouseOptions{
		Session: "ui",
		Action:  MouseActionClick,
		Col:     150,
		Row:     40,
	})
	if err == nil || !strings.Contains(err.Error(), "(150, 40)") || !strings.Contains(err.Error(), "120x36") {
		t.Fatalf("expected out-of-bounds error for (150, 40) on 120x36, got: %v", err)
	}

	// 2. Click at (24, 8) injects ^[[<0;25;9M^[[<0;25;9m
	res, err := client.Mouse(ctx, MouseOptions{
		Session: "ui",
		Action:  MouseActionClick,
		Button:  MouseButtonLeft,
		Col:     24,
		Row:     8,
		WaitFor: `\^\[\[<0;25;9M\^\[\[<0;25;9m`,
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Mouse click failed: %v", err)
	}
	if !strings.Contains(res.Text, "^[[<0;25;9M^[[<0;25;9m") {
		t.Fatalf("expected pane to contain SGR click sequence, got:\n%s", res.Text)
	}

	// 3. Drag from (10, 5) to (30, 5) injects ^[[<0;11;6M^[[<32;31;6M^[[<0;31;6m
	resDrag, err := client.Mouse(ctx, MouseOptions{
		Session: "ui",
		Action:  MouseActionDrag,
		Button:  MouseButtonLeft,
		Col:     10,
		Row:     5,
		ToCol:   30,
		ToRow:   5,
		WaitFor: `\^\[\[<0;11;6M\^\[\[<32;31;6M\^\[\[<0;31;6m`,
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Mouse drag failed: %v", err)
	}
	if !strings.Contains(resDrag.Text, "^[[<32;31;6M") {
		t.Fatalf("expected pane to contain SGR drag sequence, got:\n%s", resDrag.Text)
	}

	// 4. Scroll down 2 lines at (15, 10) injects ^[[<65;16;11M^[[<65;16;11M
	resScroll, err := client.Mouse(ctx, MouseOptions{
		Session:         "ui",
		Action:          MouseActionScroll,
		Col:             15,
		Row:             10,
		ScrollDirection: ScrollDown,
		ScrollLines:     2,
		WaitFor:         `\^\[\[<65;16;11M\^\[\[<65;16;11M`,
		Timeout:         3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Mouse scroll failed: %v", err)
	}
	if !strings.Contains(resScroll.Text, "^[[<65;16;11M^[[<65;16;11M") {
		t.Fatalf("expected pane to contain SGR scroll sequence, got:\n%s", resScroll.Text)
	}
}

func TestResolveMatchCoordsAndLiveMouseMatch(t *testing.T) {
	// 1. Pure coordinate resolution with Unicode wide prefix, multiple matches, and offsets.
	viewport := strings.Join([]string{
		"Header line",
		"│ 世界 Submit  Submit",
		"  Ask anything...",
	}, "\n")

	// "│ " = 2 cells, "世界" = 4 cells, " " = 1 cell -> first "Submit" starts at col 7, row 1.
	col, row, err := ResolveMatchCoords(viewport, "Submit", 0, 0, 0)
	if err != nil || col != 7 || row != 1 {
		t.Fatalf("expected (7,1) for first Submit, got (%d,%d) err=%v", col, row, err)
	}
	// Second "Submit": "│ 世界 Submit  " = 2 + 4 + 1 + 6 + 2 = 15; with offset (2, 0) -> (17, 1).
	col, row, err = ResolveMatchCoords(viewport, "Submit", 1, 2, 0)
	if err != nil || col != 17 || row != 1 {
		t.Fatalf("expected (17,1) for second Submit + offset (2,0), got (%d,%d) err=%v", col, row, err)
	}
	// "Ask anything..." starts at col 2, row 2.
	col, row, err = ResolveMatchCoords(viewport, `Ask anything\.\.\.`, 0, 0, 0)
	if err != nil || col != 2 || row != 2 {
		t.Fatalf("expected (2,2) for Ask anything..., got (%d,%d) err=%v", col, row, err)
	}
	// Unmatched & invalid cases.
	if _, _, err := ResolveMatchCoords(viewport, "NO_SUCH_TEXT", 0, 0, 0); err == nil {
		t.Fatalf("expected error for unmatched pattern")
	}
	if _, _, err := ResolveMatchCoords(viewport, "Submit", -1, 0, 0); err == nil {
		t.Fatalf("expected error for negative matchIndex")
	}
	if _, _, err := ResolveMatchCoords(viewport, "[unclosed", 0, 0, 0); err == nil {
		t.Fatalf("expected error for invalid regex")
	}

	// 2. Live tmux Mouse click with Match.
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-mouse-match-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	_, err = client.Start(ctx, StartOptions{
		Name:    "ui",
		Cols:    80,
		Rows:    12,
		Command: []string{"/bin/sh", "-c", "stty -icanon -echo min 1 time 0; printf 'Row0\\n    Submit   Submit\\n'; cat -u -v"},
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := client.Capture(ctx, CaptureOptions{Session: "ui", WaitFor: "Submit", Timeout: 3 * time.Second}); err != nil {
		t.Fatalf("WaitFor Submit failed: %v", err)
	}

	// Second "Submit" on row 1 is at 0-based col 13 ("    Submit   " = 4+6+3 = 13); with offset (2,0) -> (15, 1) -> 1-based (16, 2).
	res, err := client.Mouse(ctx, MouseOptions{
		Session:    "ui",
		Action:     MouseActionClick,
		Match:      "Submit",
		MatchIndex: 1,
		OffsetCol:  2,
		WaitFor:    `\^\[\[<0;16;2M\^\[\[<0;16;2m`,
		Timeout:    3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Mouse with Match failed: %v", err)
	}
	if !strings.Contains(res.Text, "^[[<0;16;2M^[[<0;16;2m") {
		t.Fatalf("expected SGR click at (16,2), got:\n%s", res.Text)
	}
}
