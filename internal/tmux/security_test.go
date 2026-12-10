package tmux

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
)

func TestConfinedServerBoundary(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprintf("network-%v", allow), func(t *testing.T) {
			if runtime.GOOS == "linux" && allow {
				if _, err := sandbox.ServerSupport(sandbox.Policy{Enabled: true, Driver: "auto", AllowNetwork: true}); err == nil {
					t.Fatal("unverified network-enabled Linux boundary accepted")
				}
				return
			}
			testConfinedServerBoundary(t, allow)
		})
	}
}
func testConfinedServerBoundary(t *testing.T, allowNetwork bool) {
	requireUnixSocket(t)
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native backend required")
	}
	ctx := context.Background()
	work := t.TempDir()
	outside := filepath.Join(t.TempDir(), "forbidden")
	foreign, err := NewClient("", fmt.Sprintf("taimux-foreign-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := foreign.Start(ctx, StartOptions{Name: "foreign", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { foreign.KillAll(ctx) })
	c, err := NewClient("", fmt.Sprintf("taimux-confined-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx) })
	policy := sandbox.Policy{Enabled: true, Driver: "auto", AllowNetwork: allowNetwork, WritablePaths: []string{work}, WorkDir: work}
	info, err := c.Start(ctx, StartOptions{Name: "secure", Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: policy})
	if err != nil {
		t.Fatal(err)
	}
	if info.Protection != "protected" {
		t.Fatalf("wrong protection: %+v", info)
	}
	res, execErr := c.Exec(ctx, ExecOptions{Session: "secure", Command: "export SAFE_STATE=kept; echo PROTECTED_EXEC_OK", Timeout: 2 * time.Second})
	if execErr != nil || res.ExitCode != 0 || !strings.Contains(res.Output, "PROTECTED_EXEC_OK") {
		t.Fatalf("protected exec failed: %+v %v", res, execErr)
	}
	res, execErr = c.Exec(ctx, ExecOptions{Session: "secure", Command: "echo $SAFE_STATE", Timeout: 2 * time.Second})
	if execErr != nil || strings.TrimSpace(res.Output) != "kept" {
		t.Fatalf("protected shell state lost: %+v %v", res, execErr)
	}
	b, err := c.sessionClient(ctx, "secure")
	if err != nil {
		t.Fatal(err)
	}
	direct, directErr := c.Exec(ctx, ExecOptions{Session: "secure", Command: shellJoin([]string{"/usr/bin/touch", outside}), Timeout: 2 * time.Second})
	if directErr != nil || direct.ExitCode == 0 {
		t.Fatalf("unauthorized pane write succeeded: %+v %v", direct, directErr)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	program := "import socket; s=socket.socket(); s.settimeout(0.5); s.connect(('127.0.0.1'," + strconv.Itoa(port) + ")); s.close()"
	network, networkErr := c.Exec(ctx, ExecOptions{Session: "secure", Command: shellJoin([]string{python, "-c", program}), Timeout: 2 * time.Second})
	if networkErr != nil || (network.ExitCode == 0) != allowNetwork {
		t.Fatalf("network policy not enforced: %+v %v", network, networkErr)
	}
	for _, command := range []string{"run-shell", "new-window"} {
		resultFile := filepath.Join(work, "network-"+command)
		probe := shellJoin([]string{python, "-c", program}) + "; printf '%s\\n' \"$?\" > " + shellQuote(resultFile)
		args := []string{command}
		if command == "new-window" {
			args = append(args, "-d", "-t", b.record.TmuxID)
		}
		args = append(args, "/bin/sh -c "+shellQuote(probe))
		if _, stderr, err := b.runDirect(ctx, false, args...); err != nil {
			t.Fatalf("launch network probe via %s: %v (%s)", command, err, stderr)
		}
		deadline := time.Now().Add(2 * time.Second)
		var result []byte
		for time.Now().Before(deadline) {
			result, _ = os.ReadFile(resultFile)
			if len(result) > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if len(result) == 0 || (strings.TrimSpace(string(result)) == "0") != allowNetwork {
			t.Fatalf("%s descendant network policy: result=%q allow=%v", command, result, allowNetwork)
		}
	}
	// Invoke process creation through the server from an unrestricted host client.
	// The created process must still inherit the server's policy.
	allowed := filepath.Join(work, "allowed")
	for _, path := range []string{outside, allowed} {
		if _, stderr, err := b.runDirect(ctx, false, "run-shell", shellJoin([]string{"/usr/bin/touch", path})); err != nil && path == allowed {
			t.Fatalf("run-shell: %v (%s)", err, stderr)
		}
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("server escaped write policy: %v", err)
	}
	if _, err := os.Stat(allowed); err != nil {
		t.Fatalf("allowed server write failed: %v", err)
	}
	// A pane cannot route an operation to a less restricted namespace server.
	line := shellJoin([]string{c.Binary, "-L", foreign.Socket, "run-shell", shellJoin([]string{"/usr/bin/touch", outside})}) + "; printf '\\nFOREIGN_ATTEMPT_DONE\\n'"
	if _, err := c.Send(ctx, SendOptions{Session: "secure", Keys: []string{line}, Enter: true, WaitFor: "^FOREIGN_ATTEMPT_DONE$", Timeout: 2 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("foreign server bypassed policy: %v", err)
	}
	foreignSocket, _, err := foreign.run(ctx, false, "display-message", "-p", "-t", "=foreign:", "#{socket_path}")
	if err != nil {
		t.Fatal(err)
	}
	explicit := shellJoin([]string{c.Binary, "-S", strings.TrimSpace(foreignSocket), "run-shell", shellJoin([]string{"/usr/bin/touch", outside})})
	if _, err := c.Exec(ctx, ExecOptions{Session: "secure", Command: explicit, Timeout: 2 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatal("explicit foreign socket escaped policy")
	}
	done := filepath.Join(work, "new-window-done")
	script := shellJoin([]string{"/usr/bin/touch", outside}) + "; " + shellJoin([]string{"/usr/bin/touch", done})
	if _, stderr, err := b.runDirect(ctx, false, "new-window", "-d", "-t", b.record.TmuxID, "/bin/sh", "-c", script); err != nil {
		t.Fatalf("new-window probe: %v %s", err, stderr)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(done); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(done); err != nil {
		t.Fatal("new-window probe never completed")
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatal("new-window bypassed filesystem policy")
	}
	out, _, err := b.runDirect(ctx, false, "display-message", "-p", "-t", "=secure:", "#{socket_path}")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) == "" {
		t.Fatal("missing dedicated endpoint")
	}
}

func TestProtectedRegistryWithWritableTemporaryAncestor(t *testing.T) {
	requireUnixSocket(t)
	ctx := context.Background()
	c, err := NewClient("", fmt.Sprintf("taimux-state-boundary-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx) })
	work := t.TempDir()
	_, err = c.Start(ctx, StartOptions{Name: "secure", Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work, "/tmp", os.TempDir()}, WorkDir: work}})
	if err != nil {
		t.Fatal(err)
	}
	root, err := stateRoot()
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "tamper-"+randomSessionID())
	if _, err := c.Exec(ctx, ExecOptions{Session: "secure", Command: shellJoin([]string{"/usr/bin/touch", target}), Timeout: 2 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("sandbox modified host registry under writable ancestor")
	}
}

func TestSocketReplacementDoesNotRedirectHostCommands(t *testing.T) {
	requireUnixSocket(t)
	ctx := context.Background()
	c, err := NewClient("", fmt.Sprintf("taimux-socket-identity-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx) })
	work := t.TempDir()
	if _, err := c.Start(ctx, StartOptions{Name: "secure", Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WorkDir: work, WritablePaths: []string{work}}}); err != nil {
		t.Fatal(err)
	}
	b, err := c.sessionClient(ctx, "secure")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := b.endpoint
	backup := endpoint + ".original"
	if err := os.Rename(endpoint, backup); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Remove(endpoint)
		if err := os.Rename(backup, endpoint); err != nil {
			t.Error(err)
		}
	}()
	if err := os.Symlink(backup, endpoint); err != nil {
		t.Fatal(err)
	}
	if _, err := c.sessionClient(ctx, "secure"); err == nil {
		t.Fatal("replaced socket was trusted")
	}
}

func TestMutablePaneSocketCannotRedirectPinnedControl(t *testing.T) {
	requireUnixSocket(t)
	ctx := context.Background()
	c, err := NewClient("", fmt.Sprintf("taimux-pinned-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := NewClient("", c.Socket+"-foreign")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx); foreign.KillAll(ctx) })
	work := t.TempDir()
	if _, err := c.Start(ctx, StartOptions{Name: "secure", Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := foreign.Start(ctx, StartOptions{Name: "foreign", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	b, err := c.sessionClient(ctx, "secure")
	if err != nil {
		t.Fatal(err)
	}
	foreignSocket, _, err := foreign.run(ctx, false, "display-message", "-p", "-t", "=foreign:", "#{socket_path}")
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(b.record.RunDir, "tmux.sock")
	backup := original + ".original"
	if err := os.Rename(original, backup); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Remove(original)
		if err := os.Rename(backup, original); err != nil {
			t.Error(err)
		}
	}()
	if err := os.Symlink(strings.TrimSpace(foreignSocket), original); err != nil {
		t.Fatal(err)
	}
	result, err := c.Exec(ctx, ExecOptions{Session: "secure", Command: "echo PINNED_SERVER_STILL_OWNS_THIS_PANE", Timeout: time.Second})
	if err != nil || !strings.Contains(result.Output, "PINNED_SERVER_STILL_OWNS_THIS_PANE") {
		t.Fatalf("mutable socket redirected control: %+v %v", result, err)
	}
	other, err := foreign.Capture(ctx, CaptureOptions{Session: "foreign"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(other.Text, "PINNED_SERVER_STILL_OWNS_THIS_PANE") {
		t.Fatal("input reached the foreign server")
	}
}

func TestBoundClientCannotAutoStartUnrestrictedReplacement(t *testing.T) {
	requireUnixSocket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := NewClient("", fmt.Sprintf("taimux-no-replacement-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(context.Background()) })
	work := t.TempDir()
	if _, err := c.Start(ctx, StartOptions{Name: "secure", Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work}}}); err != nil {
		t.Fatal(err)
	}
	b, err := c.sessionClient(ctx, "secure")
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(work, "request-started")
	release := filepath.Join(work, "release-request")
	shim := filepath.Join(work, "delayed-tmux")
	script := "#!/bin/sh\nprintf ready > " + shellQuote(marker) + "\nwhile [ ! -f " + shellQuote(release) + " ]; do sleep 0.01; done\nexec " + shellQuote(c.Binary) + " \"$@\"\n"
	if err := os.WriteFile(shim, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	delayed := *b
	delayed.Binary = shim
	done := make(chan error, 1)
	go func() {
		_, _, err := delayed.runDirect(ctx, false, "new-session", "-d", "-s", "must-not-start", "/bin/sh")
		done <- err
	}()
	defer os.WriteFile(release, []byte("release"), 0600)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := c.Kill(ctx, "secure"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(release, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("bound client auto-started an unrestricted server")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := os.Stat(b.endpoint); !os.IsNotExist(err) {
		cleanup := *b
		cleanup.record = nil
		_, _, _ = cleanup.runDirect(context.Background(), false, "kill-server")
		t.Fatal("unrestricted replacement socket appeared")
	}
}

func TestProtectedTerminationDoesNotRequireResponsiveServer(t *testing.T) {
	requireUnixSocket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := NewClient("", fmt.Sprintf("taimux-stopped-server-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(context.Background()) })
	work := t.TempDir()
	if _, err := c.Start(ctx, StartOptions{Name: "secure", Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work}}}); err != nil {
		t.Fatal(err)
	}
	b, err := c.sessionClient(ctx, "secure")
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Kill(b.record.Server.PID, unix.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if b.record.Server.matches() {
			_ = unix.Kill(b.record.Server.PID, unix.SIGCONT)
		}
	}()
	if err := c.EmergencyKill(ctx, "secure", b.record.ID); err != nil {
		t.Fatal(err)
	}
	if b.record.Server.matches() {
		t.Fatal("stopped protected server survived termination")
	}
}

func TestProtectedConnectionlessUnixSockets(t *testing.T) {
	requireUnixSocket(t)
	ctx := context.Background()
	work, err := os.MkdirTemp("/tmp", "taimux-dgram-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })
	address := filepath.Join(work, "foreign.sock")
	listener, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: address, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	c, err := NewClient("", fmt.Sprintf("taimux-dgram-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx) })
	if _, err := c.Start(ctx, StartOptions{Name: "secure", Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work}}}); err != nil {
		t.Fatal(err)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	for _, creation := range []string{"socket.socket(socket.AF_UNIX,socket.SOCK_DGRAM)", "socket.socketpair(socket.AF_UNIX,socket.SOCK_DGRAM)[0]"} {
		program := "import socket; s=" + creation + "; s.sendto(b'outside-policy'," + strconv.Quote(address) + ")"
		if _, err := c.Exec(ctx, ExecOptions{Session: "secure", Command: shellJoin([]string{python, "-c", program}), Timeout: 2 * time.Second}); err != nil {
			t.Fatal(err)
		}
		if err := listener.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		data := make([]byte, 64)
		if n, _, err := listener.ReadFromUnix(data); err == nil {
			t.Fatalf("network-disabled session sent a connectionless Unix datagram outside its namespace: %q", data[:n])
		}
	}
}

func TestPaneCannotExecuteThroughAttachedHostClient(t *testing.T) {
	requireUnixSocket(t)
	ctx := context.Background()
	c, err := NewClient("", fmt.Sprintf("taimux-client-exec-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx) })
	work := t.TempDir()
	outside := filepath.Join(t.TempDir(), "client-escape")
	if _, err := c.Start(ctx, StartOptions{Name: "secure", Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work}}}); err != nil {
		t.Fatal(err)
	}
	startWatchTestClient(t, c, "secure", true)
	b, err := c.sessionClient(ctx, "secure")
	if err != nil {
		t.Fatal(err)
	}
	command := shellJoin([]string{c.Binary, "-S", filepath.Join(b.record.RunDir, "tmux.sock"), "detach-client", "-s", b.record.TmuxID, "-E", shellJoin([]string{"/usr/bin/touch", outside})})
	if _, err := c.Exec(ctx, ExecOptions{Session: "secure", Command: command, Timeout: 2 * time.Second}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatal("pane escaped through a host client's detach-and-exec command")
	}
}
