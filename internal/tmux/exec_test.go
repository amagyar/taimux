package tmux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestExtractMarkedOutputUnit(t *testing.T) {
	id := "abc123"
	startMarker := fmt.Sprintf("__TAIMUX_%s_START__", id)
	endPrefix := fmt.Sprintf("__TAIMUX_%s_END:", id)
	endRegex := regexp.MustCompile(`^` + regexp.QuoteMeta(endPrefix) + `(-?\d+)__\s*$`)

	raw := strings.Join([]string{
		"$ printf '__TAIMUX_%s_START__\\n' 'abc123'; . '/tmp/cmd.sh'",
		"__TAIMUX_abc123_START__",
		"line 1",
		"line 2",
		"",
		"__TAIMUX_abc123_END:42__",
		"$ ",
	}, "\n")

	out, code, ok := extractMarkedOutput(raw, startMarker, endRegex)
	if !ok {
		t.Fatalf("expected markers to be found")
	}
	if code != 42 {
		t.Errorf("expected exit code 42, got %d", code)
	}
	if out != "line 1\nline 2" {
		t.Errorf("unexpected extracted output: %q", out)
	}
}

func TestExecStatefulShellExitCodeAndTimeout(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-exec-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	_, err = client.Start(ctx, StartOptions{
		Name:    "dev",
		Cols:    120,
		Rows:    36,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// 1. Stateful command execution (export + cd persist across exec calls)
	res1, err := client.Exec(ctx, ExecOptions{
		Session: "dev",
		Command: "export FOO=bar && cd /tmp && pwd",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Exec 1 failed: %v", err)
	}
	if res1.ExitCode != 0 || (!strings.HasSuffix(strings.TrimSpace(res1.Output), "/tmp")) {
		t.Fatalf("unexpected Exec 1 result: %+v", res1)
	}

	res2, err := client.Exec(ctx, ExecOptions{
		Session: "dev",
		Command: "echo $FOO",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Exec 2 failed: %v", err)
	}
	if res2.ExitCode != 0 || strings.TrimSpace(res2.Output) != "bar" {
		t.Fatalf("expected FOO=bar to persist across Exec calls, got: %+v", res2)
	}

	// 2. Non-zero exit code propagation
	res3, err := client.Exec(ctx, ExecOptions{
		Session: "dev",
		Command: "sh -c 'echo fail >&2; exit 42'",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Exec 3 failed: %v", err)
	}
	if res3.ExitCode != 42 || strings.TrimSpace(res3.Output) != "fail" {
		t.Fatalf("expected exit_code=42 and output='fail', got: %+v", res3)
	}

	// 3. Command timeout and --kill-on-timeout recovery
	res4, err := client.Exec(ctx, ExecOptions{
		Session:       "dev",
		Command:       "echo before_sleep && sleep 30",
		Timeout:       400 * time.Millisecond,
		KillOnTimeout: true,
	})
	if !errors.Is(err, ErrExecTimeout) {
		t.Fatalf("expected ErrExecTimeout, got %v", err)
	}
	if res4 == nil || !res4.TimedOut || !strings.Contains(res4.Output, "before_sleep") {
		t.Fatalf("expected partial output containing 'before_sleep' on timeout, got %+v", res4)
	}
}

func TestExecDoesNotPolluteShellHistoryAndCleansPromptEcho(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-hist-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(context.Background())
	})

	histFile := filepath.Join(t.TempDir(), "zsh_history")
	initialHist := ": 1700000000:0;echo initial_user_command\n"
	if err := os.WriteFile(histFile, []byte(initialHist), 0o600); err != nil {
		t.Fatalf("WriteFile histFile: %v", err)
	}
	t.Setenv("HISTFILE", histFile)

	shell := "/bin/sh"
	if _, err := os.Stat("/bin/zsh"); err == nil {
		shell = "/bin/zsh"
	}

	if _, err := client.Start(ctx, StartOptions{
		Name:    "hist-test",
		Cols:    120,
		Rows:    36,
		Command: []string{shell},
	}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	res, err := client.Exec(ctx, ExecOptions{
		Session: "hist-test",
		Command: "echo NO_HISTORY_POLLUTION_OK",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if strings.TrimSpace(res.Output) != "NO_HISTORY_POLLUTION_OK" {
		t.Fatalf("unexpected Exec output: %q", res.Output)
	}

	afterHist, err := os.ReadFile(histFile)
	if err != nil {
		t.Fatalf("ReadFile histFile: %v", err)
	}
	if string(afterHist) != initialHist {
		t.Fatalf("expected parent $HISTFILE to remain unchanged, got:\n%s", string(afterHist))
	}

	snap, err := client.Capture(ctx, CaptureOptions{Session: "hist-test"})
	if err != nil {
		t.Fatalf("Capture failed: %v", err)
	}
	if strings.Contains(snap.Text, "wait-for -U") || strings.Contains(snap.Text, "__taimux_ec") {
		t.Fatalf("expected terminal viewport not to contain raw wrapper boilerplate, got:\n%s", snap.Text)
	}
}
