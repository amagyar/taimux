package tmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
)

func TestWatchInputFilterStateMachine(t *testing.T) {
	var f watchInputFilter

	// Ordinary typing is ignored.
	for _, b := range []byte("echo hello\r\n") {
		if act := f.ProcessByte(b); act != watchActionNone {
			t.Fatalf("expected ordinary byte %q to produce watchActionNone, got %v", b, act)
		}
	}
	// Direct Ctrl+K triggers emergency kill.
	if act := f.ProcessByte(0x0b); act != watchActionEmergencyKill {
		t.Fatalf("expected direct Ctrl+K to trigger emergency kill, got %v", act)
	}
	// Ctrl+B followed by d triggers detach.
	if act := f.ProcessByte(0x02); act != watchActionNone {
		t.Fatalf("expected Ctrl+B to wait for next key, got %v", act)
	}
	if act := f.ProcessByte('d'); act != watchActionDetach {
		t.Fatalf("expected Ctrl+B d to trigger detach, got %v", act)
	}
	// Ctrl+B followed by Ctrl+K triggers emergency kill.
	f.ProcessByte(0x02)
	if act := f.ProcessByte(0x0b); act != watchActionEmergencyKill {
		t.Fatalf("expected Ctrl+B Ctrl+K to trigger emergency kill, got %v", act)
	}
	// Escape followed by Ctrl+K triggers emergency kill.
	f.ProcessByte(0x1b)
	if act := f.ProcessByte(0x0b); act != watchActionEmergencyKill {
		t.Fatalf("expected Escape Ctrl+K to trigger emergency kill, got %v", act)
	}
	// Prefix cancellation (Ctrl+B then x) returns to normal so Ctrl+K still works.
	f.ProcessByte(0x02)
	if act := f.ProcessByte('x'); act != watchActionNone {
		t.Fatalf("expected Ctrl+B x to cancel prefix, got %v", act)
	}
	if act := f.ProcessByte(0x0b); act != watchActionEmergencyKill {
		t.Fatalf("expected Ctrl+K after cancelled prefix to trigger emergency kill, got %v", act)
	}
}

func TestOSCSanitizingWriter(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "normal ANSI SGR and CSI passthrough",
			input: "hello \x1b[31mred\x1b[0m \x1b[2J\x1b[Hworld",
			want:  "hello \x1b[31mred\x1b[0m \x1b[2J\x1b[Hworld",
		},
		{
			name:  "benign OSC 0 title passthrough",
			input: "before\x1b]0;window title\x07after",
			want:  "before\x1b]0;window title\x07after",
		},
		{
			name:  "strip OSC 52 terminated by BEL",
			input: "A\x1b]52;c;SGVsbG8=\x07B",
			want:  "AB",
		},
		{
			name:  "strip OSC 52 terminated by ST",
			input: "A\x1b]52;c;SGVsbG8=\x1b\\B",
			want:  "AB",
		},
		{
			name:  "strip OSC 8 hyperlink with BEL and ST",
			input: "click \x1b]8;;https://evil.example\x07here\x1b]8;;\x1b\\ now",
			want:  "click here now",
		},
		{
			name:  "nested OSC inside unterminated OSC 52",
			input: "X\x1b]52;c;abc\x1b]8;;https://evil\x07Y\x1b]0;ok\x07Z",
			want:  "XY\x1b]0;ok\x07Z",
		},
		{
			name:  "malformed unterminated OSC 52 followed by CSI",
			input: "X\x1b]52;c;abc\x1b[32mgreen\x1b[0m",
			want:  "X\x1b[32mgreen\x1b[0m",
		},
		{
			name:  "malformed empty OSC 52 and OSC 8",
			input: "1\x1b]52\x072\x1b]8\x1b\\3",
			want:  "123",
		},
		{
			name:  "malformed non-numeric OSC passes through",
			input: "A\x1b]foo;bar\x07B",
			want:  "A\x1b]foo;bar\x07B",
		},
		{
			name:  "UTF-8 bytes preserved without corruption",
			input: "café 日本語 🚀\x1b]52;c;e30=\x07 done",
			want:  "café 日本語 🚀 done",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/single-write", func(t *testing.T) {
			var buf bytes.Buffer
			w := newOSCSanitizingWriter(&buf)
			if _, err := w.Write([]byte(tc.input)); err != nil {
				t.Fatalf("Write failed: %v", err)
			}
			if err := w.Flush(); err != nil {
				t.Fatalf("Flush failed: %v", err)
			}
			if buf.String() != tc.want {
				t.Fatalf("got %q, want %q", buf.String(), tc.want)
			}
		})
		t.Run(tc.name+"/byte-by-byte", func(t *testing.T) {
			var buf bytes.Buffer
			w := newOSCSanitizingWriter(&buf)
			for i := 0; i < len(tc.input); i++ {
				if _, err := w.Write([]byte{tc.input[i]}); err != nil {
					t.Fatalf("Write byte %d failed: %v", i, err)
				}
			}
			if err := w.Flush(); err != nil {
				t.Fatalf("Flush failed: %v", err)
			}
			if buf.String() != tc.want {
				t.Fatalf("byte-by-byte got %q, want %q", buf.String(), tc.want)
			}
		})
		t.Run(tc.name+"/split-chunks-3", func(t *testing.T) {
			var buf bytes.Buffer
			w := newOSCSanitizingWriter(&buf)
			for i := 0; i < len(tc.input); i += 3 {
				end := i + 3
				if end > len(tc.input) {
					end = len(tc.input)
				}
				if _, err := w.Write([]byte(tc.input[i:end])); err != nil {
					t.Fatalf("Write chunk %d failed: %v", i, err)
				}
			}
			if err := w.Flush(); err != nil {
				t.Fatalf("Flush failed: %v", err)
			}
			if buf.String() != tc.want {
				t.Fatalf("split-3 got %q, want %q", buf.String(), tc.want)
			}
		})
	}
}

func TestContainedWatcherFlockTracking(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	c := &Client{
		Socket:         "flock-watch-test",
		stateDirectory: dir,
		bound:          true,
		record: &sessionRecord{
			ID:        "sess-contained-1",
			Name:      "c1",
			Transport: transportContainer,
		},
	}

	// Initially 0 watchers.
	n, err := c.WatcherCount(context.Background(), "c1")
	if err != nil || n != 0 {
		t.Fatalf("expected 0 watchers initially, got %d (err=%v)", n, err)
	}

	// Register two active host watchers.
	rel1, err := c.registerContainedWatcher("sess-contained-1")
	if err != nil {
		t.Fatalf("register watcher 1: %v", err)
	}
	defer rel1()
	rel2, err := c.registerContainedWatcher("sess-contained-1")
	if err != nil {
		t.Fatalf("register watcher 2: %v", err)
	}
	defer rel2()

	// Create a stale unlocked lockfile (simulating a crashed watcher process).
	wDir, err := c.containedWatchersDir("sess-contained-1")
	if err != nil {
		t.Fatal(err)
	}
	stalePath := filepath.Join(wDir, "99999-stale.lock")
	if err := os.WriteFile(stalePath, nil, 0600); err != nil {
		t.Fatal(err)
	}

	// Should count only the 2 active locked watchers and self-clean the stale file.
	n, err = c.WatcherCount(context.Background(), "c1")
	if err != nil || n != 2 {
		t.Fatalf("expected 2 active watchers, got %d (err=%v)", n, err)
	}
	if _, statErr := os.Stat(stalePath); !os.IsNotExist(statErr) {
		t.Fatalf("expected stale lockfile %s to be cleaned up", stalePath)
	}

	// Release one watcher -> count drops to 1.
	rel1()
	n, err = c.WatcherCount(context.Background(), "c1")
	if err != nil || n != 1 {
		t.Fatalf("expected 1 watcher after release 1, got %d (err=%v)", n, err)
	}

	// Release second watcher -> count drops to 0.
	rel2()
	n, err = c.WatcherCount(context.Background(), "c1")
	if err != nil || n != 0 {
		t.Fatalf("expected 0 watchers after release 2, got %d (err=%v)", n, err)
	}
}

func TestLiveContainedInteractiveAndWatchAttach(t *testing.T) {
	policy := requireLiveContainedImage(t)
	workDir, err := os.MkdirTemp("/tmp", "tmx-att-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })
	policy.WorkDir = workDir

	socket := fmt.Sprintf("taimux-att-%d", time.Now().UnixNano())
	c, err := NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { _ = c.KillAll(context.Background()) })

	_, err = c.Start(ctx, StartOptions{
		Name:          "ptybox",
		Cols:          80,
		Rows:          24,
		WorkDir:       workDir,
		SandboxPolicy: policy,
	})
	if err != nil {
		t.Fatalf("Start contained session failed: %v", err)
	}

	// 1. Interactive attach on a real host PTY: verify ordinary editing, Ctrl+K editing,
	// locked 80x24 geometry (even with 100x30 host PTY), detach, and terminal restoration.
	hostMaster, hostSlave, err := openPTY()
	if err != nil {
		t.Fatalf("openPTY failed: %v", err)
	}
	defer hostMaster.Close()
	defer hostSlave.Close()
	setDefaultWinsize(int(hostSlave.Fd()), 100, 30)
	origTermios, err := getTermios(int(hostSlave.Fd()))
	if err != nil {
		t.Fatalf("getTermios failed: %v", err)
	}

	var interactiveErrBuf bytes.Buffer
	interactiveDone := make(chan error, 1)
	go func() {
		interactiveDone <- c.Attach(ctx, AttachOptions{
			Name:   "ptybox",
			Watch:  false,
			Stdin:  hostSlave,
			Stdout: hostSlave,
			Stderr: &interactiveErrBuf,
		})
	}()
	// Drain hostMaster so PTY never blocks, and signal once initial tmux output arrives.
	attachReady := make(chan struct{}, 1)
	go func() {
		buf := make([]byte, 4096)
		signaled := false
		for {
			n, rErr := hostMaster.Read(buf)
			if n > 0 && !signaled {
				signaled = true
				attachReady <- struct{}{}
			}
			if rErr != nil {
				return
			}
		}
	}()

	select {
	case <-attachReady:
		time.Sleep(300 * time.Millisecond)
	case <-time.After(5 * time.Second):
	}
	// Type "echo INTERACTIVE_OK" and press Enter.
	_, _ = hostMaster.Write([]byte("echo INTERACTIVE_OK\r"))
	time.Sleep(600 * time.Millisecond)
	// Detach cleanly via Ctrl+B d (retry once if container PTY was still settling).
	_, _ = hostMaster.Write([]byte{0x02, 'd'})

	select {
	case err := <-interactiveDone:
		if err != nil {
			t.Fatalf("interactive attach returned error: %v (stderr=%s)", err, interactiveErrBuf.String())
		}
	case <-time.After(3 * time.Second):
		_, _ = hostMaster.Write([]byte{0x02, 'd'})
		select {
		case err := <-interactiveDone:
			if err != nil {
				t.Fatalf("interactive attach returned error: %v (stderr=%s)", err, interactiveErrBuf.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("interactive attach did not exit after Ctrl+B d (stderr=%s)", interactiveErrBuf.String())
		}
	}

	// Verify terminal mode was restored.
	afterTermios, err := getTermios(int(hostSlave.Fd()))
	if err != nil {
		t.Fatalf("getTermios after detach failed: %v", err)
	}
	if afterTermios.Lflag != origTermios.Lflag {
		t.Fatalf("terminal Lflag was not restored after interactive attach: before=%v after=%v", origTermios.Lflag, afterTermios.Lflag)
	}

	// Verify command ran and geometry stayed locked at 80x24 despite 100x30 host PTY.
	capRes, err := c.Capture(ctx, CaptureOptions{Session: "ptybox"})
	if err != nil {
		t.Fatalf("Capture after interactive attach failed: %v", err)
	}
	if !strings.Contains(capRes.Text, "INTERACTIVE_OK") {
		t.Fatalf("expected interactive input to execute, got: %q", capRes.Text)
	}
	if capRes.Cols != 80 || capRes.Rows != 24 {
		t.Fatalf("expected locked 80x24 geometry, got %dx%d", capRes.Cols, capRes.Rows)
	}

	// 2. Host watch terminal proxy: two independent viewers, read-only typing blocked,
	// Ctrl+B d detaches only viewer 1, Escape + Ctrl+K terminates container including daemon!
	v1R, v1W, _ := os.Pipe()
	v2R, v2W, _ := os.Pipe()
	defer v1R.Close()
	defer v1W.Close()
	defer v2R.Close()
	defer v2W.Close()

	var v1Out, v1Err, v2Out, v2Err syncBuffer
	v1Done := make(chan error, 1)
	v2Done := make(chan error, 1)

	waitForWatchOutput := func(label string, buf *syncBuffer, done <-chan error) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if buf.Len() > 0 {
				return
			}
			select {
			case err := <-done:
				t.Fatalf("%s exited before producing output: %v", label, err)
			default:
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s output", label)
	}

	go func() {
		v1Done <- c.Attach(ctx, AttachOptions{Name: "ptybox", Watch: true, Stdin: v1R, Stdout: &v1Out, Stderr: &v1Err})
	}()
	waitForWatchOutput("viewer 1", &v1Out, v1Done)
	go func() {
		v2Done <- c.Attach(ctx, AttachOptions{Name: "ptybox", Watch: true, Stdin: v2R, Stdout: &v2Out, Stderr: &v2Err})
	}()
	waitForWatchOutput("viewer 2", &v2Out, v2Done)

	// Send ordinary typing to viewer 1 -> must NOT reach shell.
	_, _ = v1W.Write([]byte("echo WATCH_SHOULD_NOT_RUN\r"))
	time.Sleep(300 * time.Millisecond)

	// Viewer 1 detaches via Ctrl+B d -> viewer 1 exits, session and viewer 2 remain alive.
	_, _ = v1W.Write([]byte{0x02, 'd'})
	select {
	case err := <-v1Done:
		if err != nil {
			t.Fatalf("viewer 1 detach returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("viewer 1 did not detach on Ctrl+B d")
	}
	if !c.HasSession(ctx, "ptybox") {
		t.Fatalf("session disappeared after ordinary watch detach")
	}

	capWatch, err := c.Capture(ctx, CaptureOptions{Session: "ptybox"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(capWatch.Text, "WATCH_SHOULD_NOT_RUN") {
		t.Fatalf("read-only watch input leaked to contained shell: %q", capWatch.Text)
	}

	// Verify contained server cannot execute on the host through a host watcher
	// (neither via tmux detach-client -E nor via command-like output).
	// Attach a dedicated viewer 3 so detach-client inside the container cannot
	// disrupt viewer 2, and assert no host command executes.
	v3R, v3W, _ := os.Pipe()
	defer v3R.Close()
	defer v3W.Close()
	var v3Out, v3Err syncBuffer
	v3Done := make(chan error, 1)
	go func() {
		v3Done <- c.Attach(ctx, AttachOptions{Name: "ptybox", Watch: true, Stdin: v3R, Stdout: &v3Out, Stderr: &v3Err})
	}()
	waitForWatchOutput("viewer 3", &v3Out, v3Done)

	hostPwnPath := filepath.Join("/tmp", fmt.Sprintf("taimux-host-pwn-%d", time.Now().UnixNano()))
	t.Cleanup(func() { _ = os.Remove(hostPwnPath) })
	boundWatch, err := c.Bind(ctx, "ptybox")
	if err != nil {
		t.Fatalf("Bind for watch isolation check failed: %v", err)
	}
	_, _, _ = boundWatch.runDirect(ctx, false, "run-shell", fmt.Sprintf("tmux -S /run/taimux/tmux.sock detach-client -E 'touch %s' || true", hostPwnPath))
	fakeHostCmd := fmt.Sprintf("echo 'touch %s'", hostPwnPath)
	_, _ = c.Send(ctx, SendOptions{Session: "ptybox", Text: &fakeHostCmd, Enter: true, Timeout: 5 * time.Second})
	time.Sleep(300 * time.Millisecond)
	if _, statErr := os.Stat(hostPwnPath); statErr == nil {
		t.Fatalf("contained server unexpectedly executed host command via watcher (%s exists)", hostPwnPath)
	}
	// Detach viewer 3 cleanly if still attached.
	_, _ = v3W.Write([]byte{0x02, 'd'})
	select {
	case <-v3Done:
	case <-time.After(3 * time.Second):
	}

	// Viewer 2 (or a freshly attached viewer if detach-client detached all contained clients)
	// presses Escape followed by Ctrl+K -> host proxy tears down container.
	select {
	case <-v2Done:
		// Re-attach viewer 2 if in-container detach-client detached it.
		v2R2, v2W2, _ := os.Pipe()
		defer v2R2.Close()
		defer v2W2.Close()
		var v2Out2 syncBuffer
		v2Err = syncBuffer{}
		v2Done = make(chan error, 1)
		go func() {
			v2Done <- c.Attach(ctx, AttachOptions{Name: "ptybox", Watch: true, Stdin: v2R2, Stdout: &v2Out2, Stderr: &v2Err})
		}()
		waitForWatchOutput("viewer 2 re-attach", &v2Out2, v2Done)
		v2W = v2W2
	default:
	}
	_, _ = v2W.Write([]byte{0x1b, 0x0b})
	select {
	case err := <-v2Done:
		if err != nil {
			t.Fatalf("viewer 2 emergency kill returned error: %v (stderr=%s)", err, v2Err.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("viewer 2 did not finish emergency kill")
	}
	if !strings.Contains(v2Err.String(), `Session "ptybox" was terminated.`) {
		t.Fatalf("expected termination message on stderr, got %q", v2Err.String())
	}
	listAfter, err := c.List(ctx)
	if err != nil || len(listAfter) != 0 {
		t.Fatalf("expected 0 sessions after watch emergency kill, got %+v err=%v", listAfter, err)
	}
}

type failingEngineRunner struct{}

func (failingEngineRunner) LookPath(name string) (string, error) { return "/nonexistent/" + name, nil }
func (failingEngineRunner) Run(_ context.Context, _ string, _ ...string) (string, string, error) {
	return "", "Cannot connect to Podman VM", errors.New("exit status 125")
}

func TestContainedWatchEmergencyFailureReportsTargetAndRetainsRecord(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "safe")
	c := &Client{Socket: "watch-fail-test", stateDirectory: dir}
	rec := sessionRecord{
		ID:               "sess-fail-1",
		Name:             "unreach",
		ExecutionMode:    "full",
		Transport:        transportContainer,
		TransportVersion: transportVersionV1,
		CleanupScope:     CleanupScopeContainer,
		PolicyVersion:    policyVersion,
		Protected:        true,
		Driver:           "podman",
		TmuxID:           "$1",
		Runtime: &containerRuntime{
			Engine:         "podman",
			EngineContext:  "podman:vm",
			ContainerID:    "cid-unreach-1",
			OwnershipLabel: "own-unreach-1",
			ImageID:        "sha256:img",
			SocketPath:     sandbox.ContainerSocketPath,
		},
	}
	if err := c.writeRegistry(registry{Version: registryVersionCurrent, Namespace: c.Socket, Sessions: map[string]sessionRecord{"unreach": rec}}); err != nil {
		t.Fatal(err)
	}

	c.containerAdapter = sandbox.NewEngineAdapter("podman", "/opt/podman/bin/podman", failingEngineRunner{})
	err := c.terminateContained(context.Background(), rec)
	if err == nil || !strings.Contains(err.Error(), "unconfirmed termination") || !strings.Contains(err.Error(), "cid-unreach-1") {
		t.Fatalf("expected unconfirmed termination error naming container ID, got %v", err)
	}

	// Record MUST be retained with TeardownState="unconfirmed" for reconciliation.
	rAfter, readErr := c.readRegistry()
	if readErr != nil {
		t.Fatal(readErr)
	}
	retained, ok := rAfter.Sessions["unreach"]
	if !ok {
		t.Fatalf("expected record to be retained on unconfirmed teardown, but it was deleted")
	}
	if retained.TeardownState != "unconfirmed" || retained.TeardownError == "" {
		t.Fatalf("expected TeardownState=unconfirmed and non-empty TeardownError, got %+v", retained)
	}
}

type switchableRunner struct {
	fail atomic.Bool
	base sandbox.OSCommandRunner
}

func (s *switchableRunner) LookPath(name string) (string, error) {
	return s.base.LookPath(name)
}

func (s *switchableRunner) Run(ctx context.Context, name string, args ...string) (string, string, error) {
	if s.fail.Load() {
		return "", "Cannot connect to Podman VM", errors.New("exit status 125")
	}
	return s.base.Run(ctx, name, args...)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestLiveContainedWatchEmergencyFailureThroughAttachProxy(t *testing.T) {
	policy := requireLiveContainedImage(t)
	workDir, err := os.MkdirTemp("/tmp", "tmx-wfail-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })
	policy.WorkDir = workDir

	socket := fmt.Sprintf("taimux-wfail-%d", time.Now().UnixNano())
	c, err := NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	t.Cleanup(func() {
		realClient, _ := NewClient("", socket)
		if realClient != nil {
			_ = realClient.KillAll(context.Background())
		}
	})

	if _, err := c.Start(ctx, StartOptions{Name: "failwatch", WorkDir: workDir, SandboxPolicy: policy}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	bound, err := c.Bind(ctx, "failwatch")
	if err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	cid := bound.record.Runtime.ContainerID

	runner := &switchableRunner{}
	bound.containerAdapter = sandbox.NewEngineAdapter(policy.Engine, "", runner)

	inR, inW, _ := os.Pipe()
	defer inR.Close()
	defer inW.Close()
	var outBuf syncBuffer
	var errBuf bytes.Buffer
	done := make(chan error, 1)

	go func() {
		done <- bound.Attach(ctx, AttachOptions{
			Name:   "failwatch",
			Watch:  true,
			Stdin:  inR,
			Stdout: &outBuf,
			Stderr: &errBuf,
		})
	}()

	// Wait until the watch proxy is live and streaming terminal output before simulating outage.
	readyDeadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(readyDeadline) && outBuf.Len() == 0 {
		time.Sleep(50 * time.Millisecond)
	}
	if outBuf.Len() == 0 {
		t.Fatalf("watch proxy never started streaming output")
	}

	runner.fail.Store(true)
	_, _ = inW.Write([]byte{0x0b}) // Ctrl+K

	select {
	case attachErr := <-done:
		if attachErr == nil {
			t.Fatalf("expected non-nil error from watch Attach on unconfirmed teardown")
		}
		if !strings.Contains(errBuf.String(), `Emergency termination failed for session "failwatch"`) || !strings.Contains(errBuf.String(), cid) {
			t.Fatalf("expected target-specific stderr failure naming session and container %s, got: %q", cid, errBuf.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("watch Attach did not return after Ctrl+K teardown failure")
	}

	rAfter, readErr := c.readRegistry()
	if readErr != nil {
		t.Fatal(readErr)
	}
	retained, ok := rAfter.Sessions["failwatch"]
	if !ok || retained.TeardownState != "unconfirmed" {
		t.Fatalf("expected retained record with TeardownState=unconfirmed, got ok=%v rec=%+v", ok, retained)
	}
}
