package tmux

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBuildAttachArgs(t *testing.T) {
	c := &Client{Binary: "/usr/bin/tmux", Socket: "taimux", bound: true}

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

	// The private watch table uses read-only-permitted detach-client -E.
	bindings, stderr, err := client.run(ctx, false, "list-keys", "-T", testWatchTable(t, client, "watched"))
	if err != nil {
		t.Fatalf("list-keys failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(bindings, "C-k") || !strings.Contains(bindings, "detach-client -E") || !strings.Contains(bindings, "__watch-kill") || strings.Contains(bindings, "#{session_name}") {
		t.Fatalf("expected a private watch binding to the literal-identity termination helper, got:\n%s", bindings)
	}

	// Verify escape-sequence hardening options are applied on watch setup.
	setClipboard, stderr, err := client.run(ctx, false, "show-options", "-s", "-v", "set-clipboard")
	if err != nil {
		t.Fatalf("show-options set-clipboard failed: %v (%s)", err, stderr)
	}
	if strings.TrimSpace(setClipboard) != "off" {
		t.Errorf("expected set-clipboard=off, got %q", strings.TrimSpace(setClipboard))
	}
	watchTarget := client.watchSessionTarget(ctx, "watched")
	if allowPassthrough, ptStderr, ptErr := client.run(ctx, false, "show-options", "-t", watchTarget, "-v", "allow-passthrough"); ptErr == nil {
		if strings.TrimSpace(allowPassthrough) != "off" {
			t.Errorf("expected allow-passthrough=off, got %q", strings.TrimSpace(allowPassthrough))
		}
	} else if !isUnsupportedTmuxOption(ptStderr) {
		t.Fatalf("show-options allow-passthrough failed unexpectedly: %v (%s)", ptErr, ptStderr)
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
	bindingsAfter, _, _ := client.run(ctx, false, "list-keys", "-T", testWatchTable(t, client, "watched"))
	if strings.Contains(bindingsAfter, "__watch-kill") {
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
	roCmd := watchScriptCommand(roCtx, client, "lab", true)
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
		out, _, _ := listTestWatchClients(ctx, client, "lab", "#{client_name}|#{client_readonly}|#{client_control_mode}")
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			parts := strings.Split(line, "|")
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
		Text:    literalText("echo SEND_OK_WHILE_WATCHING"),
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
		Text:    literalText("stty -icanon -echo min 1 time 0; printf 'MOUSE_WATCH_READY\\n'; cat -u -v"),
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
	roCmd := watchScriptCommand(roCtx, client, "term1", true)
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
		if wc, _ := client.WatcherCount(ctx, "term1"); wc > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	wc, err := client.WatcherCount(ctx, "term1")
	if err != nil || wc != 1 {
		t.Fatalf("expected term1 WatcherCount=1, got %d (err=%v)", wc, err)
	}
	if wc2, err := client.WatcherCount(ctx, "term2"); err != nil || wc2 != 0 {
		t.Fatalf("expected term2 WatcherCount=0, got %d (err=%v)", wc2, err)
	}
	// Verify List populates Watchers per session.
	sessions, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	gotWatchers := map[string]int{}
	for _, s := range sessions {
		gotWatchers[s.Name] = s.Watchers
	}
	if gotWatchers["term1"] != 1 || gotWatchers["term2"] != 0 {
		t.Fatalf("expected List Watchers term1=1 term2=0, got %+v", gotWatchers)
	}

	// Simulate term2 watcher detaching/cleaning up while term1 is still being watched
	if err := client.CleanupWatchMode(ctx, "term2"); err != nil {
		t.Fatalf("CleanupWatchMode(term2) failed: %v", err)
	}

	// Cleaning another session must not remove this active watcher's table.
	bindings, _, err := client.run(ctx, false, "list-keys", "-T", testWatchTable(t, client, "term1"))
	if err != nil {
		t.Fatalf("list-keys failed: %v", err)
	}
	if !strings.Contains(bindings, "C-k") || strings.Contains(bindings, "#{session_name}") {
		t.Fatalf("expected C-k kill binding to remain active while term1 watcher is attached, got:\n%s", bindings)
	}

	// Now detach the last viewer and remove only that session's unused table.
	roCancel()
	_ = roCmd.Wait()
	for i := 0; i < 20; i++ {
		if wc, _ := client.WatcherCount(ctx, "term1"); wc == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if wc, _ := client.WatcherCount(ctx, "term1"); wc != 0 {
		t.Fatalf("expected term1 WatcherCount=0 after detach, got %d", wc)
	}
	if err := client.CleanupWatchMode(ctx, "term1"); err != nil {
		t.Fatalf("CleanupWatchMode(term1) failed: %v", err)
	}
	bindingsAfter, _, _ := client.run(ctx, false, "list-keys", "-T", testWatchTable(t, client, "term1"))
	if strings.Contains(bindingsAfter, "__watch-kill") {
		t.Fatalf("expected C-k binding to be removed after last watcher detached, got:\n%s", bindingsAfter)
	}
}

// script's argument syntax differs between BSD/macOS and util-linux.
func watchScriptCommand(ctx context.Context, c *Client, name string, watch bool) *exec.Cmd {
	args := append([]string{c.Binary}, c.BuildAttachArgs(name, watch)...)
	if runtime.GOOS == "linux" {
		return exec.CommandContext(ctx, "script", "-q", "-c", shellJoin(args), "/dev/null")
	}
	return exec.CommandContext(ctx, "script", append([]string{"-q", "/dev/null"}, args...)...)
}

func testWatchTable(t *testing.T, c *Client, name string) string {
	t.Helper()
	out, _, err := c.run(context.Background(), false, "display-message", "-p", "-t", "="+name+":", "#{session_id}")
	if err != nil {
		t.Fatal(err)
	}
	return c.watchTable(strings.TrimSpace(out))
}

func listTestWatchClients(ctx context.Context, c *Client, name, format string) (string, string, error) {
	b, err := c.sessionClient(ctx, name)
	if err != nil {
		return "", "", err
	}
	target := b.watchSessionTarget(ctx, name)
	if target == "" {
		return "", "", fmt.Errorf("watch view not ready")
	}
	return b.runDirect(ctx, false, "list-clients", "-t", target, "-F", format)
}

func startWatchTestClient(t *testing.T, c *Client, name string, watch bool) io.WriteCloser {
	t.Helper()
	if watch {
		buildWatchHelper(t, c)
		if err := c.ConfigureWatchMode(context.Background(), name); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := watchScriptCommand(ctx, c, name, watch)
	cmd.Env = append(cleanTmuxEnv(os.Environ()), "TERM=xterm-256color")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cancel(); cmd.Wait() })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out, _, _ := c.run(context.Background(), false, "list-clients", "-t", "="+name, "-F", "#{client_control_mode} #{client_readonly} #{client_key_table}")
		if watch {
			out, _, _ = listTestWatchClients(ctx, c, name, "#{client_control_mode} #{client_readonly} #{client_key_table}")
		}
		for _, line := range strings.Split(out, "\n") {
			if watch && strings.HasPrefix(line, "0 1 taimux-watch-") || !watch && strings.HasPrefix(line, "0 0 ") {
				return in
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("human client did not attach with expected key table")
	return nil
}

var (
	watchHelperOnce sync.Once
	watchHelperPath string
	watchHelperErr  error
)

func buildWatchHelper(t *testing.T, c *Client) {
	t.Helper()
	if c.helperBinary != "" {
		return
	}
	if envBin := os.Getenv("TAIMUX_TEST_BINARY"); envBin != "" {
		c.helperBinary = envBin
		return
	}
	watchHelperOnce.Do(func() {
		dir, err := os.MkdirTemp("", "taimux-watch-helper-*")
		if err != nil {
			watchHelperErr = err
			return
		}
		bin := filepath.Join(dir, "taimux")
		build := exec.Command("go", "build", "-o", bin, "../../cmd/taimux")
		if out, err := build.CombinedOutput(); err != nil {
			watchHelperErr = fmt.Errorf("build watch helper: %v (%s)", err, out)
			return
		}
		watchHelperPath = bin
	})
	if watchHelperErr != nil {
		t.Fatal(watchHelperErr)
	}
	c.helperBinary = watchHelperPath
}

func TestProtectedWatchFromLaunchingTerminal(t *testing.T) {
	requireUnixSocket(t)
	c, err := NewClient("", fmt.Sprintf("taimux-launch-tty-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { c.KillAll(ctx) })
	buildWatchHelper(t, c)
	work := t.TempDir()
	config := "sandbox:\n  enabled: true\n  driver: auto\n  allow_network: false\n  writable_paths: [\".\"]\nrecording:\n  enabled: false\n"
	if err := os.WriteFile(filepath.Join(work, ".taimux.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	// Both CLI invocations must share a controlling terminal. Starting the
	// server from the test process and attaching through a separate PTY misses
	// the orphaned-background-group EIO on macOS.
	base := []string{c.helperBinary, "--socket", c.Socket, "--tmux-bin", c.Binary}
	start := shellJoin(append(append([]string{}, base...), "start", "secure", "--", "/bin/sh"))
	attach := shellJoin(append(append([]string{}, base...), "attach", "-w", "secure"))
	command := start + " && " + attach
	ptyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "linux" {
		cmd = exec.CommandContext(ptyCtx, "script", "-q", "-e", "-c", command, "/dev/null")
	} else {
		cmd = exec.CommandContext(ptyCtx, "script", "-q", "/dev/null", "/bin/sh", "-c", command)
	}
	cmd.Dir = work
	cmd.Env = append(cleanTmuxEnv(os.Environ()), "TERM=xterm-256color")
	output, err := os.Create(filepath.Join(work, "watch-output"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	cmd.Stdout, cmd.Stderr = output, output
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	var watchErr error
	go func() { watchErr = cmd.Wait(); close(finished) }()
	t.Cleanup(func() { cancel(); <-finished })
	waitForTable := func(prefix bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		var out string
		for time.Now().Before(deadline) {
			select {
			case <-finished:
				data, _ := os.ReadFile(output.Name())
				t.Fatalf("watch exited before processing terminal input: %v (%q)", watchErr, data)
			default:
			}
			out, _, _ = listTestWatchClients(ctx, c, "secure", "#{client_control_mode} #{client_readonly} #{client_key_table}")
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				if prefix && (line == "0 1 prefix" || strings.HasPrefix(line, "0 1 taimux-watch-") && strings.HasSuffix(line, "-prefix")) ||
					!prefix && strings.HasPrefix(line, "0 1 taimux-watch-") && !strings.HasSuffix(line, "-prefix") {
					return
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		data, _ := os.ReadFile(output.Name())
		t.Fatalf("watch did not reach expected key table (prefix=%v, clients=%q): %q", prefix, out, data)
	}
	waitForTable(false)
	if _, err := in.Write([]byte("ignored input\r")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := in.Write([]byte{2}); err != nil {
		t.Fatal(err)
	}
	// Seeing the prefix table proves the server read from the launching TTY.
	waitForTable(true)
	if _, err := in.Write([]byte("d")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
		if watchErr != nil {
			t.Fatalf("normal watch detach failed: %v", watchErr)
		}
	case <-ptyCtx.Done():
		t.Fatal("watch detach did not finish")
	}
	if !c.HasSession(ctx, "secure") {
		t.Fatal("normal watch detach terminated the protected session")
	}
}

func TestEmergencyKillFromLiveWatch(t *testing.T) {
	requireUnixSocket(t)
	c, err := NewClient("", fmt.Sprintf("taimux-watch-live-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { c.KillAll(ctx) })
	for _, name := range []string{"target", "other"} {
		if _, err := c.Start(ctx, StartOptions{Name: name, Command: []string{"/bin/sh"}}); err != nil {
			t.Fatal(err)
		}
		if err := c.ConfigureWatchMode(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	background, err := c.Exec(ctx, ExecOptions{Session: "target", Command: `sh -c 'trap "" HUP TERM; sleep 300' & echo $!`, Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(background.Output))
	if err != nil {
		t.Fatal(err)
	}
	child, err := identifyProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	in := startWatchTestClient(t, c, "target", true)
	other := startWatchTestClient(t, c, "other", true)
	// Input must remain ignored, and the special table must rearm after it.
	if _, err := in.Write([]byte("ignored input\r")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := in.Write([]byte{11}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for (c.HasSession(ctx, "target") || child.matches()) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if c.HasSession(ctx, "target") {
		t.Fatal("emergency Ctrl+K left the session running")
	}
	if !c.HasSession(ctx, "other") {
		t.Fatal("wrong session terminated")
	}
	if child.matches() {
		t.Fatal("emergency kill left a signal-resistant background child alive")
	}
	if _, err := other.Write([]byte{2, 'd'}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if !c.HasSession(ctx, "other") {
		t.Fatal("normal detach killed the session")
	}
}

func TestInteractiveCtrlKWithWatcher(t *testing.T) {
	requireUnixSocket(t)
	c, err := NewClient("", fmt.Sprintf("taimux-watch-input-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { c.KillAll(ctx) })
	if _, err := c.Start(ctx, StartOptions{Name: "input", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	// Simulate the old global binding left on an existing server.
	if _, stderr, err := c.run(ctx, false, "bind-key", "-T", "root", "C-k", "detach-client", "-E", "tmux kill-session -t '=#{session_name}'"); err != nil {
		t.Fatalf("legacy fixture: %v %s", err, stderr)
	}
	if err := c.ConfigureWatchMode(ctx, "input"); err != nil {
		t.Fatal(err)
	}
	startWatchTestClient(t, c, "input", true)
	in := startWatchTestClient(t, c, "input", false)
	if _, err := c.Send(ctx, SendOptions{Session: "input", Keys: []string{"stty -icanon -echo; printf READY_CTRLK; cat -v"}, Enter: true, WaitFor: "READY_CTRLK", Timeout: 3 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Write([]byte{11}); err != nil {
		t.Fatal(err)
	}
	snap, err := c.Capture(ctx, CaptureOptions{Session: "input", WaitFor: `\^K`, Timeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("Ctrl+K did not reach interactive pane: %v (%+v)", err, snap)
	}
}

func TestFormatWatchHUDProtectionBadges(t *testing.T) {
	cases := []struct {
		protection string
		wantBadge  string
	}{
		{"protected", "SANDBOXED"},
		{"unrestricted", "UNRESTRICTED"},
		{"legacy_unverified", "LEGACY"},
	}
	for _, tc := range cases {
		for _, useWatchName := range []bool{true, false} {
			left, right := formatWatchHUD(tc.protection, useWatchName)
			if !strings.Contains(left, tc.wantBadge) {
				t.Fatalf("protection=%s useWatchName=%v: expected badge %q in %q", tc.protection, useWatchName, tc.wantBadge, left)
			}
			if !strings.Contains(right, "EMERGENCY KILL") {
				t.Fatalf("expected EMERGENCY KILL in right HUD: %q", right)
			}
		}
	}
}

func TestNativeWatchEmergencyKillFailureReattaches(t *testing.T) {
	requireUnixSocket(t)
	c, err := NewClient("", fmt.Sprintf("taimux-watch-reattach-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { _ = c.KillAll(ctx) })

	buildWatchHelper(t, c)
	realBin := c.helperBinary

	work := t.TempDir()
	killMarker := filepath.Join(work, "kill-attempted")
	wrapperPath := filepath.Join(work, "taimux-failing-kill")
	wrapperScript := fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "__watch-kill" ]; then
    touch %s
    echo "simulated emergency kill failure" >&2
    exit 1
  fi
done
exec %s "$@"
`, shellQuote(killMarker), shellQuote(realBin))
	if err := os.WriteFile(wrapperPath, []byte(wrapperScript), 0700); err != nil {
		t.Fatal(err)
	}
	c.helperBinary = wrapperPath

	if _, err := c.Start(ctx, StartOptions{Name: "stuck", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.ConfigureWatchMode(ctx, "stuck"); err != nil {
		t.Fatal(err)
	}

	ptyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := watchScriptCommand(ptyCtx, c, "stuck", true)
	cmd.Env = append(cleanTmuxEnv(os.Environ()), "TERM=xterm-256color")
	outFile, err := os.Create(filepath.Join(work, "watch-out"))
	if err != nil {
		t.Fatal(err)
	}
	defer outFile.Close()
	cmd.Stdout, cmd.Stderr = outFile, outFile
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	var watchErr error
	go func() { watchErr = cmd.Wait(); close(finished) }()
	t.Cleanup(func() { cancel(); <-finished })

	waitForWatcher := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			out, _, _ := listTestWatchClients(ctx, c, "stuck", "#{client_control_mode} #{client_readonly} #{client_key_table}")
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				if strings.HasPrefix(line, "0 1 taimux-watch-") {
					return
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		data, _ := os.ReadFile(outFile.Name())
		t.Fatalf("watcher did not attach to stuck session; output=%q", string(data))
	}

	// 1. Wait for initial watch attach.
	waitForWatcher()

	// 2. Press Ctrl+K; wrapper fails __watch-kill and should re-attach watcher.
	if _, err := in.Write([]byte{0x0b}); err != nil {
		t.Fatal(err)
	}

	// Wait until the kill attempt marker exists.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(killMarker); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(killMarker); err != nil {
		t.Fatalf("expected __watch-kill to be invoked on Ctrl+K")
	}

	// 3. Session must still exist and watcher must re-attach without exiting.
	waitForWatcher()
	select {
	case <-finished:
		data, _ := os.ReadFile(outFile.Name())
		t.Fatalf("watcher exited instead of re-attaching after failed kill: err=%v output=%q", watchErr, string(data))
	default:
	}
	if !c.HasSession(ctx, "stuck") {
		t.Fatal("session disappeared despite simulated kill failure")
	}
	data, _ := os.ReadFile(outFile.Name())
	if !strings.Contains(string(data), "Emergency termination failed for session stuck") {
		t.Fatalf("expected actionable failure message in watcher output, got: %q", string(data))
	}

	// 4. Re-attached watcher can still detach cleanly with Ctrl+B d.
	if _, err := in.Write([]byte{0x02, 'd'}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
		if watchErr != nil {
			t.Fatalf("re-attached watcher detach failed: %v", watchErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("re-attached watcher did not exit on Ctrl+B d")
	}
}
