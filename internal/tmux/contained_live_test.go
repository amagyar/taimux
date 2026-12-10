package tmux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
)

func requireLiveContainedImage(t *testing.T) sandbox.Policy {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p, required := sandbox.ConformancePolicyFromEnv()
	adapter, _, err := sandbox.ResolveFullEngine(ctx, p, runtime.GOOS, sandbox.OSCommandRunner{}, sandbox.DefaultCapabilityMatrix)
	if err != nil {
		if required {
			t.Fatalf("required full-containment engine %q unavailable on %s: %v", p.Engine, runtime.GOOS, err)
		}
		t.Skipf("skipping live contained test (%s unavailable on %s): %v", p.Engine, runtime.GOOS, err)
	}
	p.Engine = adapter.Engine
	if _, err := sandbox.ResolveAndProbeImage(ctx, adapter, p.EffectiveImage(), nil); err != nil {
		if required {
			t.Fatalf("required conformance image %q unavailable on %s/%s: %v", p.EffectiveImage(), adapter.Engine, runtime.GOOS, err)
		}
		t.Skipf("skipping live contained test (image unavailable): %v", err)
	}
	return p
}

func TestLiveContainedSessionOperationsAndExec(t *testing.T) {
	policy := requireLiveContainedImage(t)
	workDir, err := os.MkdirTemp("/tmp", "tmx-live-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })
	policy.WorkDir = workDir

	socket := fmt.Sprintf("taimux-contained-%d", time.Now().UnixNano())
	c, err := NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { _ = c.KillAll(context.Background()) })

	// 1. Start full-containment session with fixed geometry 90x28.
	info, err := c.Start(ctx, StartOptions{
		Name:          "box1",
		Cols:          90,
		Rows:          28,
		WorkDir:       workDir,
		SandboxPolicy: policy,
	})
	if err != nil {
		t.Fatalf("Start contained session failed: %v", err)
	}
	if info.ExecutionMode != "full" || info.CleanupScope != CleanupScopeContainer || info.Protection != "protected" {
		t.Fatalf("unexpected SessionInfo metadata: %+v", info)
	}
	if info.Cols != 90 || info.Rows != 28 {
		t.Fatalf("expected 90x28 geometry, got %dx%d", info.Cols, info.Rows)
	}

	// 2. List returns the full session.
	list, err := c.List(ctx)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(list) != 1 || list[0].Name != "box1" || list[0].ExecutionMode != "full" || list[0].ID != info.ID {
		t.Fatalf("unexpected List result: %+v", list)
	}

	// 3. Send + WaitFor + Capture.
	text := "echo CONTAINER_SEND_OK"
	capRes, err := c.Send(ctx, SendOptions{
		Session: "box1",
		Text:    &text,
		Enter:   true,
		WaitFor: "CONTAINER_SEND_OK",
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	if !strings.Contains(capRes.Text, "CONTAINER_SEND_OK") || capRes.Cols != 90 || capRes.Rows != 28 {
		t.Fatalf("unexpected CaptureResult after Send: cols=%d rows=%d text=%q", capRes.Cols, capRes.Rows, capRes.Text)
	}

	// 4. Wait settle + Capture with ANSI.
	waitRes, err := c.Wait(ctx, WaitOptions{
		Session: "box1",
		For:     50 * time.Millisecond,
		Settle:  100 * time.Millisecond,
		Timeout: 5 * time.Second,
	})
	if err != nil || waitRes.Cols != 90 || waitRes.Rows != 28 {
		t.Fatalf("Wait failed: err=%v res=%+v", err, waitRes)
	}

	// 5. Stateful ExecContained: export + cd persists across calls, no host registry mounted.
	exec1, err := c.ExecContained(ctx, ExecOptions{
		Session: "box1",
		Command: "export TAIMUX_STATE=persisted_99; cd /tmp; pwd",
		Timeout: 10 * time.Second,
	})
	if err != nil || exec1.ExitCode != 0 || strings.TrimSpace(exec1.Output) != "/tmp" {
		t.Fatalf("exec1 failed: err=%v res=%+v", err, exec1)
	}
	exec2, err := c.ExecContained(ctx, ExecOptions{
		Session: "box1",
		Command: `printf '%s|%s' "$TAIMUX_STATE" "$PWD"`,
		Timeout: 10 * time.Second,
	})
	if err != nil || exec2.ExitCode != 0 || exec2.Output != "persisted_99|/tmp" {
		t.Fatalf("exec2 state did not persist: err=%v res=%+v", err, exec2)
	}

	// 6. Non-zero exit code.
	execErrCode, err := c.ExecContained(ctx, ExecOptions{
		Session: "box1",
		Command: "sh -c 'echo fail-msg; exit 7'",
		Timeout: 10 * time.Second,
	})
	if err != nil || execErrCode.ExitCode != 7 || !strings.Contains(execErrCode.Output, "fail-msg") {
		t.Fatalf("expected exit code 7 with output, got err=%v res=%+v", err, execErrCode)
	}

	// 7. Absence of host registry mounts inside container.
	hostStateCheck, err := c.ExecContained(ctx, ExecOptions{
		Session: "box1",
		Command: fmt.Sprintf("ls -d /tmp/taimux-state-%d 2>/dev/null || echo NO_HOST_STATE", os.Getuid()),
		Timeout: 10 * time.Second,
	})
	if err != nil || !strings.Contains(hostStateCheck.Output, "NO_HOST_STATE") {
		t.Fatalf("host state directory unexpectedly visible inside container: err=%v res=%+v", err, hostStateCheck)
	}

	// 8. Timeout + KillOnTimeout recovers shell.
	timeoutRes, err := c.ExecContained(ctx, ExecOptions{
		Session:       "box1",
		Command:       "sleep 30",
		Timeout:       700 * time.Millisecond,
		KillOnTimeout: true,
	})
	if !errors.Is(err, ErrExecTimeout) || timeoutRes == nil || !timeoutRes.TimedOut {
		t.Fatalf("expected ErrExecTimeout with TimedOut=true, got err=%v res=%+v", err, timeoutRes)
	}
	// Shell should be responsive again after Ctrl+C.
	afterTimeout, err := c.ExecContained(ctx, ExecOptions{
		Session: "box1",
		Command: "echo RECOVERED",
		Timeout: 10 * time.Second,
	})
	if err != nil || afterTimeout.ExitCode != 0 || strings.TrimSpace(afterTimeout.Output) != "RECOVERED" {
		t.Fatalf("shell did not recover after KillOnTimeout: err=%v res=%+v", err, afterTimeout)
	}

	// 8b. Server-created process via tmux run-shell obeys container filesystem and network policy.
	bound, err := c.Bind(ctx, "box1")
	if err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	if _, stderr, err := bound.runDirect(ctx, false, "run-shell", "echo runshell_ok > /workspace/runshell-ok.txt"); err != nil {
		t.Fatalf("allowed run-shell workspace write failed: %v (%s)", err, stderr)
	}
	if data, rErr := os.ReadFile(filepath.Join(workDir, "runshell-ok.txt")); rErr != nil || strings.TrimSpace(string(data)) != "runshell_ok" {
		t.Fatalf("expected runshell-ok.txt on host, got %q err=%v", string(data), rErr)
	}
	if _, _, err := bound.runDirect(ctx, false, "run-shell", "touch /etc/runshell-denied"); err == nil {
		t.Fatalf("expected run-shell write to read-only /etc to fail")
	}
	if _, _, err := bound.runDirect(ctx, false, "run-shell", "python3 -c \"import socket; socket.create_connection(('1.1.1.1', 80), timeout=2)\""); err == nil {
		t.Fatalf("expected run-shell external network connection to fail with allow_network=false")
	}

	// 8c. Mouse click over container transport preserves locked 90x28 geometry.
	mouseRes, err := c.Mouse(ctx, MouseOptions{
		Session: "box1",
		Action:  "click",
		Button:  "left",
		Col:     2,
		Row:     2,
		Settle:  100 * time.Millisecond,
		Timeout: 5 * time.Second,
	})
	if err != nil || mouseRes.Cols != 90 || mouseRes.Rows != 28 {
		t.Fatalf("Mouse failed: err=%v res=%+v", err, mouseRes)
	}

	// 9. Kill terminates and removes container and clears registry.
	if err := c.Kill(ctx, "box1"); err != nil {
		t.Fatalf("Kill contained session failed: %v", err)
	}
	listAfter, err := c.List(ctx)
	if err != nil || len(listAfter) != 0 {
		t.Fatalf("expected 0 sessions after Kill, got %+v err=%v", listAfter, err)
	}
}
