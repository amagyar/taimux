package tmux

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCompileMultilineRegex(t *testing.T) {
	re, err := compileMultilineRegex("^>>> ")
	if err != nil {
		t.Fatalf("compileMultilineRegex failed: %v", err)
	}
	sample := "Python 3.12\nType help\n>>> "
	if !re.MatchString(sample) {
		t.Fatalf("expected ^>>> to match multiline sample %q", sample)
	}
}

func TestSendKeysWaitForAndSettle(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-send-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	_, err = client.Start(ctx, StartOptions{
		Name:    "repl",
		Cols:    100,
		Rows:    30,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// 1. Send command with --wait-for matching output line
	res, err := client.Send(ctx, SendOptions{
		Session: "repl",
		Keys:    []string{"sleep 0.1; printf '>>> READY_PROMPT\\n'"},
		Enter:   true,
		WaitFor: "^>>> READY_PROMPT",
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Send with WaitFor failed: %v", err)
	}
	if !strings.Contains(res.Text, ">>> READY_PROMPT") {
		t.Fatalf("expected viewport text to contain '>>> READY_PROMPT', got:\n%s", res.Text)
	}

	// 2. Send command that updates screen twice and verify --settle waits until stable
	start := time.Now()
	res2, err := client.Send(ctx, SendOptions{
		Session: "repl",
		Keys:    []string{"printf 'step1\\n'; sleep 0.1; printf 'step2_settled\\n'"},
		Enter:   true,
		Settle:  200 * time.Millisecond,
		Timeout: 3 * time.Second,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Send with Settle failed: %v", err)
	}
	if !strings.Contains(res2.Text, "step2_settled") {
		t.Fatalf("expected settled viewport to contain 'step2_settled', got:\n%s", res2.Text)
	}
	if elapsed < 250*time.Millisecond {
		t.Fatalf("expected Settle to wait at least 250ms, returned in %s", elapsed)
	}

	// 3. Verify timeout when --wait-for pattern never appears
	_, err = client.Send(ctx, SendOptions{
		Session: "repl",
		Keys:    []string{"echo nope"},
		Enter:   true,
		WaitFor: "^NEVER_MATCHING_TOKEN_99999$",
		Timeout: 200 * time.Millisecond,
	})
	if !errors.Is(err, ErrWaitTimeout) {
		t.Fatalf("expected ErrWaitTimeout, got %v", err)
	}
}

func TestWaitForNewNonBlankSettleScrollbackStylesAndWait(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-erg-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(context.Background())
	})

	_, err = client.Start(ctx, StartOptions{
		Name:    "chat",
		Cols:    80,
		Rows:    10,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// 1. Seed initial "And now?" prompt on screen
	if _, err := client.Send(ctx, SendOptions{
		Session: "chat",
		Text:    literalText("printf 'Answer 1\\nAnd now?\\n'"),
		Enter:   true,
		WaitFor: "^And now\\?$",
		Timeout: 3 * time.Second,
	}); err != nil {
		t.Fatalf("initial Send failed: %v", err)
	}

	// 2. Send a second turn that sleeps 150ms before printing a 2nd "And now?" and verify WaitForNew
	// does NOT match the stale 1st "And now?" immediately.
	start := time.Now()
	resNew, err := client.Send(ctx, SendOptions{
		Session:    "chat",
		Text:       literalText("sleep 0.15; printf 'Answer 2\\nAnd now?\\n'"),
		Enter:      true,
		WaitForNew: "^And now\\?$",
		Timeout:    3 * time.Second,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Send with WaitForNew failed: %v", err)
	}
	if elapsed < 120*time.Millisecond || !strings.Contains(resNew.Text, "Answer 2") {
		t.Fatalf("expected WaitForNew to wait >=120ms for Answer 2, elapsed=%s text=\n%s", elapsed, resNew.Text)
	}

	// 3. Test non-blank --settle on a freshly started slow-drawing session
	_, err = client.Start(ctx, StartOptions{
		Name:    "slow-tui",
		Cols:    80,
		Rows:    10,
		Command: []string{"/bin/sh", "-c", "sleep 0.25; printf '\\033[1;32mFIRST_FRAME_DRAWN\\033[0m\\n'; sleep 10"},
	})
	if err != nil {
		t.Fatalf("Start slow-tui failed: %v", err)
	}
	settleSnap, err := client.Capture(ctx, CaptureOptions{
		Session: "slow-tui",
		Settle:  100 * time.Millisecond,
		Timeout: 3 * time.Second,
		Styles:  true,
	})
	if err != nil {
		t.Fatalf("Capture slow-tui with Settle failed: %v", err)
	}
	if !strings.Contains(settleSnap.Text, "FIRST_FRAME_DRAWN") {
		t.Fatalf("expected Settle to wait past initial blank screen for FIRST_FRAME_DRAWN, got:\n%s", settleSnap.Text)
	}
	if len(settleSnap.Styles) == 0 || settleSnap.Styles[0].Text != "FIRST_FRAME_DRAWN" || !settleSnap.Styles[0].Bold {
		t.Fatalf("expected Styles to include bold FIRST_FRAME_DRAWN span, got: %+v", settleSnap.Styles)
	}

	// 4. Test Scrollback capturing lines scrolled off a 10-row viewport
	if _, err := client.Exec(ctx, ExecOptions{
		Session: "chat",
		Command: "i=1; while [ $i -le 25 ]; do printf 'SCROLL_LINE_%02d\\n' $i; i=$((i+1)); done",
		Timeout: 5 * time.Second,
	}); err != nil {
		t.Fatalf("Exec scroll lines failed: %v", err)
	}
	noScrollSnap, err := client.Capture(ctx, CaptureOptions{Session: "chat"})
	if err != nil {
		t.Fatalf("Capture without scrollback failed: %v", err)
	}
	if strings.Contains(noScrollSnap.Text, "SCROLL_LINE_01") {
		t.Fatalf("expected SCROLL_LINE_01 to have scrolled off 10-row viewport, got:\n%s", noScrollSnap.Text)
	}
	scrollSnap, err := client.Capture(ctx, CaptureOptions{
		Session:    "chat",
		Scrollback: 40,
	})
	if err != nil {
		t.Fatalf("Capture with Scrollback=40 failed: %v", err)
	}
	if !strings.Contains(scrollSnap.Text, "SCROLL_LINE_01") || !strings.Contains(scrollSnap.Text, "SCROLL_LINE_25") {
		t.Fatalf("expected Scrollback=40 to include both SCROLL_LINE_01 and SCROLL_LINE_25, got:\n%s", scrollSnap.Text)
	}

	// 5. Test Client.Wait (--for)
	waitStart := time.Now()
	if _, err := client.Wait(ctx, WaitOptions{
		Session: "chat",
		For:     100 * time.Millisecond,
	}); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if time.Since(waitStart) < 90*time.Millisecond {
		t.Fatalf("expected Wait(100ms) to pause at least 90ms")
	}
}

func literalText(text string) *string { return &text }
