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
