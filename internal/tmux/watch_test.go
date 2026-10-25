package tmux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestBuildAttachArgs(t *testing.T) {
	c := &Client{Binary: "/usr/bin/tmux", Socket: "taimux"}

	watchArgs := c.BuildAttachArgs("agent-1", true)
	wantWatch := "-L taimux attach-session -t =agent-1 -r -f read-only,ignore-size"
	if strings.Join(watchArgs, " ") != wantWatch {
		t.Fatalf("unexpected watch attach args:\ngot:  %s\nwant: %s", strings.Join(watchArgs, " "), wantWatch)
	}

	interactiveArgs := c.BuildAttachArgs("agent-1", false)
	wantInteractive := "-L taimux attach-session -t =agent-1 -f ignore-size"
	if strings.Join(interactiveArgs, " ") != wantInteractive {
		t.Fatalf("unexpected interactive attach args:\ngot:  %s\nwant: %s", strings.Join(interactiveArgs, " "), wantInteractive)
	}
}

func TestConfigureWatchModeAndEmergencyKillBinding(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-watch-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	_, err = client.Start(ctx, StartOptions{
		Name:    "watched",
		Cols:    100,
		Rows:    30,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	if err := client.ConfigureWatchMode(ctx, "watched"); err != nil {
		t.Fatalf("ConfigureWatchMode failed: %v", err)
	}

	// Verify status HUD is enabled and uses client_readonly conditional for TAIMUX WATCH vs TAIMUX INTERACTIVE
	statusLeft, stderr, err := client.run(ctx, false, "show-options", "-t", "watched", "-v", "status-left")
	if err != nil {
		t.Fatalf("show-options status-left failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(statusLeft, "client_readonly") || !strings.Contains(statusLeft, "TAIMUX WATCH") || !strings.Contains(statusLeft, "TAIMUX INTERACTIVE") {
		t.Errorf("expected status-left to contain client_readonly, TAIMUX WATCH, and TAIMUX INTERACTIVE, got %q", statusLeft)
	}

	statusRight, stderr, err := client.run(ctx, false, "show-options", "-t", "watched", "-v", "status-right")
	if err != nil {
		t.Fatalf("show-options status-right failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(statusRight, "client_readonly") || !strings.Contains(statusRight, "EMERGENCY KILL") {
		t.Errorf("expected status-right to contain client_readonly and EMERGENCY KILL, got %q", statusRight)
	}

	// Verify C-k binding in root keytable uses detach-client -E (permitted in read-only mode)
	bindings, stderr, err := client.run(ctx, false, "list-keys", "-T", "root")
	if err != nil {
		t.Fatalf("list-keys failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(bindings, "C-k") || !strings.Contains(bindings, "detach-client -E") || !strings.Contains(bindings, "kill-session") || !strings.Contains(bindings, "#{session_name}") {
		t.Fatalf("expected root keytable to bind C-k to detach-client -E ... kill-session -t '=#{session_name}', got:\n%s", bindings)
	}

	// Verify CleanupWatchMode unbinds C-k and turns status HUD off
	if err := client.CleanupWatchMode(ctx, "watched"); err != nil {
		t.Fatalf("CleanupWatchMode failed: %v", err)
	}
	statusState, stderr, err := client.run(ctx, false, "show-options", "-t", "watched", "-v", "status")
	if err != nil {
		t.Fatalf("show-options status failed: %v (%s)", err, stderr)
	}
	if strings.TrimSpace(statusState) != "off" {
		t.Errorf("expected status=off after CleanupWatchMode, got %q", strings.TrimSpace(statusState))
	}
	bindingsAfter, _, _ := client.run(ctx, false, "list-keys", "-T", "root")
	if strings.Contains(bindingsAfter, "kill-session") {
		t.Errorf("expected C-k kill-session binding to be removed after CleanupWatchMode, got:\n%s", bindingsAfter)
	}
}

func TestReadOnlyWatcherAllowsExecSendAndMouseWhileIgnoringWatcherKeys(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-ro-watch-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	_, err = client.Start(ctx, StartOptions{
		Name:    "lab",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	if err := client.ConfigureWatchMode(ctx, "lab"); err != nil {
		t.Fatalf("ConfigureWatchMode failed: %v", err)
	}

	// Attach a read-only watcher via `script -q /dev/null tmux -L <sock> attach-session -t =lab -r -f read-only,ignore-size`
	roCtx, roCancel := context.WithCancel(ctx)
	defer roCancel()
	roCmd := exec.CommandContext(roCtx, "script", append([]string{"-q", "/dev/null", client.Binary}, client.BuildAttachArgs("lab", true)...)...)
	roCmd.Env = append(cleanTmuxEnv(os.Environ()), "TERM=xterm-256color")
	roStdin, err := roCmd.StdinPipe()
	if err != nil {
		t.Fatalf("roCmd.StdinPipe: %v", err)
	}
	defer roStdin.Close()
	if err := roCmd.Start(); err != nil {
		t.Fatalf("failed to start read-only watcher: %v", err)
	}
	defer func() {
		roCancel()
		_ = roCmd.Wait()
	}()

	// Wait until the read-only client is registered on the session
	deadline := time.Now().Add(2 * time.Second)
	hasReadOnlyClient := false
	for time.Now().Before(deadline) {
		out, _, _ := client.run(ctx, false, "list-clients", "-t", "=lab", "-F", "#{client_name}\t#{client_readonly}\t#{client_control_mode}")
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			parts := strings.Split(line, "\t")
			if len(parts) >= 3 && parts[1] == "1" && parts[2] == "0" {
				hasReadOnlyClient = true
				break
			}
		}
		if hasReadOnlyClient {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !hasReadOnlyClient {
		t.Fatalf("expected read-only watcher client to be attached to session 'lab'")
	}

	// 1. Verify keys typed into the watcher's terminal are ignored (watcher remains read-only)
	if _, err := roStdin.Write([]byte("echo WATCHER_KEYS_MUST_BE_IGNORED\r\n")); err != nil {
		t.Fatalf("write to roStdin failed: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	snapAfterWatcherKeys, err := client.Capture(ctx, CaptureOptions{Session: "lab"})
	if err != nil {
		t.Fatalf("Capture after watcher keys failed: %v", err)
	}
	if strings.Contains(snapAfterWatcherKeys.Text, "WATCHER_KEYS_MUST_BE_IGNORED") {
		t.Fatalf("read-only watcher allowed keys to reach pane:\n%s", snapAfterWatcherKeys.Text)
	}

	// 2. Verify Exec succeeds while read-only watcher is attached (and after watcher input activity)
	execRes, err := client.Exec(ctx, ExecOptions{
		Session: "lab",
		Command: "echo EXEC_OK_WHILE_WATCHING",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Exec failed while read-only watcher attached: %v", err)
	}
	if strings.TrimSpace(execRes.Output) != "EXEC_OK_WHILE_WATCHING" || execRes.ExitCode != 0 {
		t.Fatalf("unexpected Exec result: %+v", execRes)
	}

	// 3. Verify Exec KillOnTimeout (C-c via send-keys) succeeds while read-only watcher is attached
	_, timeoutErr := client.Exec(ctx, ExecOptions{
		Session:       "lab",
		Command:       "sleep 10",
		Timeout:       200 * time.Millisecond,
		KillOnTimeout: true,
	})
	if timeoutErr == nil {
		t.Fatalf("expected sleep 10 to time out")
	}

	// 4. Verify Send with Enter: true and with C-c succeeds while read-only watcher is attached
	sendSnap, err := client.Send(ctx, SendOptions{
		Session: "lab",
		Keys:    []string{"-l", "echo SEND_OK_WHILE_WATCHING"},
		Enter:   true,
		WaitFor: "SEND_OK_WHILE_WATCHING",
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Send (--enter) failed while read-only watcher attached: %v", err)
	}
	if !strings.Contains(sendSnap.Text, "SEND_OK_WHILE_WATCHING") {
		t.Fatalf("expected SEND_OK_WHILE_WATCHING in viewport, got:\n%s", sendSnap.Text)
	}

	if _, err := client.Send(ctx, SendOptions{
		Session: "lab",
		Keys:    []string{"C-c"},
		Settle:  100 * time.Millisecond,
		Timeout: 2 * time.Second,
	}); err != nil {
		t.Fatalf("Send (C-c) failed while read-only watcher attached: %v", err)
	}

	// 5. Verify Mouse (click) succeeds and reaches the pane while read-only watcher is attached
	if _, err := client.Send(ctx, SendOptions{
		Session: "lab",
		Keys:    []string{"-l", "stty -icanon -echo min 1 time 0; printf 'MOUSE_WATCH_READY\\n'; cat -u -v"},
		Enter:   true,
		WaitFor: "MOUSE_WATCH_READY",
		Timeout: 3 * time.Second,
	}); err != nil {
		t.Fatalf("failed to start raw mouse listener: %v", err)
	}

	mouseSnap, err := client.Mouse(ctx, MouseOptions{
		Session: "lab",
		Action:  MouseActionClick,
		Button:  MouseButtonLeft,
		Col:     12,
		Row:     4,
		WaitFor: `\[\[<0;13;5M`,
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("Mouse click failed while read-only watcher attached: %v", err)
	}
	if !strings.Contains(mouseSnap.Text, "^[[<0;13;5M^[[<0;13;5m") {
		t.Fatalf("expected SGR click sequence in pane while watching, got:\n%s", mouseSnap.Text)
	}
}

func TestMultiSessionWatchPreservesKillSwitchUntilLastWatcherDetaches(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-multi-watch-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(context.Background())
	})

	for _, name := range []string{"term1", "term2"} {
		if _, err := client.Start(ctx, StartOptions{
			Name:    name,
			Cols:    80,
			Rows:    24,
			Command: []string{"/bin/sh"},
		}); err != nil {
			t.Fatalf("Start(%s) failed: %v", name, err)
		}
		if err := client.ConfigureWatchMode(ctx, name); err != nil {
			t.Fatalf("ConfigureWatchMode(%s) failed: %v", name, err)
		}
	}

	// Attach a read-only watcher to term1
	roCtx, roCancel := context.WithCancel(ctx)
	defer roCancel()
	roCmd := exec.CommandContext(roCtx, "script", append([]string{"-q", "/dev/null", client.Binary}, client.BuildAttachArgs("term1", true)...)...)
	roCmd.Env = append(cleanTmuxEnv(os.Environ()), "TERM=xterm-256color")
	roStdin, err := roCmd.StdinPipe()
	if err != nil {
		t.Fatalf("roCmd.StdinPipe: %v", err)
	}
	defer roStdin.Close()
	if err := roCmd.Start(); err != nil {
		t.Fatalf("failed to start term1 read-only watcher: %v", err)
	}
	defer func() {
		roCancel()
		_ = roCmd.Wait()
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if client.hasReadOnlyWatchers(ctx) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !client.hasReadOnlyWatchers(ctx) {
		t.Fatalf("expected term1 read-only watcher to be active")
	}

	// Simulate term2 watcher detaching/cleaning up while term1 is still being watched
	if err := client.CleanupWatchMode(ctx, "term2"); err != nil {
		t.Fatalf("CleanupWatchMode(term2) failed: %v", err)
	}

	// C-k must remain bound in root keytable because term1 still has a read-only watcher attached!
	bindings, _, err := client.run(ctx, false, "list-keys", "-T", "root")
	if err != nil {
		t.Fatalf("list-keys failed: %v", err)
	}
	if !strings.Contains(bindings, "C-k") || !strings.Contains(bindings, "#{session_name}") {
		t.Fatalf("expected C-k kill binding to remain active while term1 watcher is attached, got:\n%s", bindings)
	}

	// Now detach term1 watcher and run CleanupWatchMode(term1); C-k should be unbound
	roCancel()
	_ = roCmd.Wait()
	for i := 0; i < 20 && client.hasReadOnlyWatchers(ctx); i++ {
		time.Sleep(25 * time.Millisecond)
	}
	if err := client.CleanupWatchMode(ctx, "term1"); err != nil {
		t.Fatalf("CleanupWatchMode(term1) failed: %v", err)
	}
	bindingsAfter, _, _ := client.run(ctx, false, "list-keys", "-T", "root")
	if strings.Contains(bindingsAfter, "kill-session") {
		t.Fatalf("expected C-k binding to be removed after last watcher detached, got:\n%s", bindingsAfter)
	}
}
