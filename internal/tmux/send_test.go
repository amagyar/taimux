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

func TestDeadPaneCaptureSendMouseAndWait(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-dead-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	// 1. Alive pane reports PaneDead=false, ExitCode=nil.
	if _, err := client.Start(ctx, StartOptions{
		Name:    "alive",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	}); err != nil {
		t.Fatalf("Start alive failed: %v", err)
	}
	aliveSnap, err := client.Capture(ctx, CaptureOptions{Session: "alive"})
	if err != nil {
		t.Fatalf("Capture alive failed: %v", err)
	}
	if aliveSnap.PaneDead || aliveSnap.ExitCode != nil {
		t.Fatalf("expected alive pane to have PaneDead=false ExitCode=nil, got PaneDead=%v ExitCode=%v", aliveSnap.PaneDead, aliveSnap.ExitCode)
	}

	// 2. Exited pane with exit code 0 reports PaneDead=true, ExitCode=0.
	if _, err := client.Start(ctx, StartOptions{
		Name:    "zero",
		Cols:    80,
		Rows:    24,
		Keep:    true,
		Command: []string{"/bin/sh", "-c", "echo done_ok; exit 0"},
	}); err != nil {
		t.Fatalf("Start zero failed: %v", err)
	}
	var zeroSnap *CaptureResult
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, err := client.Capture(ctx, CaptureOptions{Session: "zero"})
		if err != nil {
			t.Fatalf("Capture zero failed: %v", err)
		}
		if snap.PaneDead {
			zeroSnap = snap
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if zeroSnap == nil || !zeroSnap.PaneDead || zeroSnap.ExitCode == nil || *zeroSnap.ExitCode != 0 {
		t.Fatalf("expected zero pane dead with exit 0, got %+v", zeroSnap)
	}
	if !strings.Contains(zeroSnap.Text, "done_ok") {
		t.Fatalf("expected zero pane text to contain done_ok, got %q", zeroSnap.Text)
	}

	// 3. Exited pane with non-zero exit code 2: Capture succeeds with metadata; Send & Mouse fail immediately.
	if _, err := client.Start(ctx, StartOptions{
		Name:    "fail2",
		Cols:    80,
		Rows:    24,
		Keep:    true,
		Command: []string{"/bin/sh", "-c", "echo fatal_err; exit 2"},
	}); err != nil {
		t.Fatalf("Start fail2 failed: %v", err)
	}
	var failSnap *CaptureResult
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, err := client.Capture(ctx, CaptureOptions{Session: "fail2"})
		if err != nil {
			t.Fatalf("Capture fail2 failed: %v", err)
		}
		if snap.PaneDead {
			failSnap = snap
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if failSnap == nil || !failSnap.PaneDead || failSnap.ExitCode == nil || *failSnap.ExitCode != 2 {
		t.Fatalf("expected fail2 pane dead with exit 2, got %+v", failSnap)
	}
	if !strings.Contains(failSnap.Text, "fatal_err") {
		t.Fatalf("expected fail2 pane text to contain fatal_err, got %q", failSnap.Text)
	}

	// Send fails immediately with ErrSessionEnded.
	_, sendErr := client.Send(ctx, SendOptions{Session: "fail2", Text: literalText("hi"), Enter: true})
	if !errors.Is(sendErr, ErrSessionEnded) {
		t.Fatalf("expected ErrSessionEnded from Send on dead pane, got %v", sendErr)
	}
	if !strings.Contains(sendErr.Error(), `session "fail2" ended (exit 2)`) {
		t.Fatalf("unexpected Send error message: %v", sendErr)
	}

	// Mouse click and scroll fail immediately with ErrSessionEnded.
	_, clickErr := client.Mouse(ctx, MouseOptions{Session: "fail2", Action: MouseActionClick, Col: 1, Row: 1})
	if !errors.Is(clickErr, ErrSessionEnded) {
		t.Fatalf("expected ErrSessionEnded from Mouse click on dead pane, got %v", clickErr)
	}
	_, scrollErr := client.Mouse(ctx, MouseOptions{Session: "fail2", Action: MouseActionScroll, Col: 1, Row: 1, ScrollDirection: ScrollDown})
	if !errors.Is(scrollErr, ErrSessionEnded) {
		t.Fatalf("expected ErrSessionEnded from Mouse scroll on dead pane, got %v", scrollErr)
	}

	// 4. Mid-wait exit aborts immediately instead of waiting for timeout, returning final screen + ErrSessionEnded.
	if _, err := client.Start(ctx, StartOptions{
		Name:    "midwait",
		Cols:    80,
		Rows:    24,
		Keep:    true,
		Command: []string{"/bin/sh", "-c", "echo booting; sleep 0.3; echo crashed; exit 42"},
	}); err != nil {
		t.Fatalf("Start midwait failed: %v", err)
	}
	startWait := time.Now()
	waitSnap, waitErr := client.Wait(ctx, WaitOptions{
		Session: "midwait",
		Settle:  5 * time.Second,
		Timeout: 15 * time.Second,
	})
	elapsed := time.Since(startWait)
	if !errors.Is(waitErr, ErrSessionEnded) {
		t.Fatalf("expected ErrSessionEnded from Wait when pane dies mid-wait, got %v", waitErr)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("expected Wait to abort promptly on pane death, took %s", elapsed)
	}
	if !strings.Contains(waitErr.Error(), `session "midwait" ended (exit 42)`) {
		t.Fatalf("unexpected Wait error message: %v", waitErr)
	}
	if waitSnap == nil || !strings.Contains(waitSnap.Text, "crashed") {
		t.Fatalf("expected Wait to return final screen containing 'crashed', got %+v", waitSnap)
	}

	// Capture with --wait-for on already-dead pane also aborts immediately with ErrSessionEnded + final screen.
	capWaitSnap, capWaitErr := client.Capture(ctx, CaptureOptions{
		Session: "midwait",
		WaitFor: "never_gonna_appear",
		Timeout: 15 * time.Second,
	})
	if !errors.Is(capWaitErr, ErrSessionEnded) {
		t.Fatalf("expected ErrSessionEnded from Capture --wait-for on dead pane, got %v", capWaitErr)
	}
	if capWaitSnap == nil || !strings.Contains(capWaitSnap.Text, "crashed") {
		t.Fatalf("expected Capture --wait-for to return final screen, got %+v", capWaitSnap)
	}
}

func TestSendEnterDelayAndWaitForGone(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-ed-wfg-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	if _, err := client.Start(ctx, StartOptions{
		Name:    "ui",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// 1. Negative EnterDelay rejected before transmission.
	if _, err := client.Send(ctx, SendOptions{
		Session:    "ui",
		Text:       literalText("echo NEVER_SENT"),
		Enter:      true,
		EnterDelay: -10 * time.Millisecond,
	}); err == nil {
		t.Fatalf("expected negative EnterDelay to be rejected")
	}

	// 2. Positive EnterDelay pauses between payload and Enter.
	start := time.Now()
	res, err := client.Send(ctx, SendOptions{
		Session:    "ui",
		Text:       literalText("echo DELAYED_OK"),
		Enter:      true,
		EnterDelay: 200 * time.Millisecond,
		WaitFor:    "DELAYED_OK",
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Send with EnterDelay failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 180*time.Millisecond {
		t.Fatalf("expected Send with 200ms EnterDelay to take >= 180ms, took %s", elapsed)
	}
	if !strings.Contains(res.Text, "DELAYED_OK") {
		t.Fatalf("expected DELAYED_OK in output, got:\n%s", res.Text)
	}

	// 3. Context cancellation during EnterDelay aborts promptly.
	cancelCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	cancelStart := time.Now()
	_, cancelErr := client.Send(cancelCtx, SendOptions{
		Session:    "ui",
		Text:       literalText("echo CANCEL_TEST"),
		Enter:      true,
		EnterDelay: 2 * time.Second,
	})
	if !errors.Is(cancelErr, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded during EnterDelay, got %v", cancelErr)
	}
	if elapsed := time.Since(cancelStart); elapsed > 1500*time.Millisecond {
		t.Fatalf("expected context cancel during EnterDelay to abort promptly (took %s)", elapsed)
	}
	// Clear partial line in shell.
	_, _ = client.Send(ctx, SendOptions{Session: "ui", Keys: []string{"C-c"}, Settle: 100 * time.Millisecond})

	// 4. Invalid WaitForGone regex fails before sending keys.
	if _, err := client.Send(ctx, SendOptions{
		Session:     "ui",
		Text:        literalText("echo BAD_REGEX_NEVER"),
		Enter:       true,
		WaitForGone: "[unclosed",
	}); err == nil {
		t.Fatalf("expected invalid WaitForGone regex to fail")
	}

	// 5. WaitForGone blocks while spinner/Thinking... is visible and returns once it disappears.
	if _, err := client.Send(ctx, SendOptions{
		Session: "ui",
		Text:    literalText(`printf '\033[2J\033[HThinking...\n'; sleep 0.35; printf '\033[2J\033[HFINAL_ANSWER\n'`),
		Enter:   true,
		WaitFor: `Thinking\.\.\.`,
		Timeout: 5 * time.Second,
	}); err != nil {
		t.Fatalf("Send spinner command failed: %v", err)
	}

	goneStart := time.Now()
	goneSnap, err := client.Wait(ctx, WaitOptions{
		Session:     "ui",
		WaitForGone: `Thinking\.\.\.`,
		Settle:      100 * time.Millisecond,
		Timeout:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Wait --wait-for-gone failed: %v", err)
	}
	if time.Since(goneStart) < 200*time.Millisecond {
		t.Fatalf("expected WaitForGone to block while Thinking... was visible, returned in %s", time.Since(goneStart))
	}
	if strings.Contains(goneSnap.Text, "Thinking...") || !strings.Contains(goneSnap.Text, "FINAL_ANSWER") {
		t.Fatalf("unexpected WaitForGone viewport:\n%s", goneSnap.Text)
	}

	// 6. WaitForGone times out if pattern remains present.
	if _, err := client.Capture(ctx, CaptureOptions{
		Session:     "ui",
		WaitForGone: "FINAL_ANSWER",
		Timeout:     250 * time.Millisecond,
	}); !errors.Is(err, ErrWaitTimeout) {
		t.Fatalf("expected ErrWaitTimeout when WaitForGone pattern stays on screen, got %v", err)
	}
}
