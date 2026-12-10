package tmux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
	"golang.org/x/sys/unix"
)

func TestWatchEmergencySurvivesPrefixCancellation(t *testing.T) {
	requireUnixSocket(t)
	ctx := context.Background()
	c, err := NewClient("", fmt.Sprintf("taimux-watch-prefix-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx) })
	if _, err := c.Start(ctx, StartOptions{Name: "watched", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	in := startWatchTestClient(t, c, "watched", true)
	if list, err := c.List(ctx); err != nil || len(list) != 1 || list[0].Name != "watched" {
		t.Fatalf("internal watch view leaked into session list: %+v %v", list, err)
	}
	if _, err := in.Write([]byte{2, 27}); err != nil {
		t.Fatal(err)
	}
	// Allow Escape's key-decoding timeout to finish before pressing Ctrl+K.
	time.Sleep(time.Second)
	out, _, err := listTestWatchClients(ctx, c, "watched", "#{client_key_table}")
	if err != nil || !strings.HasPrefix(strings.TrimSpace(out), "taimux-watch-") {
		t.Fatalf("watch table lost: %q %v", out, err)
	}
	if _, err := in.Write([]byte{11}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for c.HasSession(ctx, "watched") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if c.HasSession(ctx, "watched") {
		t.Fatal("emergency key did not terminate watched session after prefix cancellation")
	}
}

func TestProtectedTerminationOwnsReparentedChildren(t *testing.T) {
	for _, mode := range []string{"kill", "emergency", "ended-pane"} {
		t.Run(mode, func(t *testing.T) {
			requireUnixSocket(t)
			ctx := context.Background()
			c, err := NewClient("", fmt.Sprintf("taimux-orphan-owned-%d", time.Now().UnixNano()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.KillAll(ctx) })
			var child, untouched processIdentity
			for _, name := range []string{"secure", "other"} {
				work := t.TempDir()
				if _, err := c.Start(ctx, StartOptions{Name: name, Command: []string{"/bin/sh"}, WorkDir: work, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WorkDir: work, WritablePaths: []string{work}}}); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(work, "child.pid")
				command := shellJoin([]string{"/bin/sh", "-c", "sleep 60 </dev/null >/dev/null 2>&1 & echo $! > " + shellQuote(path)})
				if _, err := c.Exec(ctx, ExecOptions{Session: name, Command: command, Timeout: 2 * time.Second}); err != nil {
					t.Fatal(err)
				}
				var owned processIdentity
				if runtime.GOOS == "darwin" {
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
					if err != nil {
						t.Fatal(err)
					}
					owned, err = identifyProcess(pid)
					if err != nil {
						t.Fatal(err)
					}
				} else {
					b, err := c.sessionClient(ctx, name)
					if err != nil {
						t.Fatal(err)
					}
					ids, err := descendants(ctx, []int{b.record.Server.PID})
					if err != nil {
						t.Fatal(err)
					}
					for _, id := range ids {
						out, _ := exec.Command("ps", "-p", strconv.Itoa(id.PID), "-o", "comm=").Output()
						if strings.TrimSpace(string(out)) == "sleep" {
							owned = id
							break
						}
					}
					if owned.PID == 0 {
						t.Fatal("generated sleep process not found beneath PID namespace launcher")
					}
				}
				t.Cleanup(func() {
					if owned.matches() {
						_ = unix.Kill(owned.PID, unix.SIGKILL)
					}
				})
				if name == "secure" {
					child = owned
				} else {
					untouched = owned
				}
			}
			b, err := c.sessionClient(ctx, "secure")
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "kill":
				err = c.Kill(ctx, "secure")
			case "emergency":
				in := startWatchTestClient(t, c, "secure", true)
				_, err = in.Write([]byte{11})
				deadline := time.Now().Add(3 * time.Second)
				for child.matches() && time.Now().Before(deadline) {
					time.Sleep(20 * time.Millisecond)
				}
			case "ended-pane":
				if _, sendErr := b.sendKeys(ctx, "secure", "-l", "exit"); sendErr != nil {
					t.Fatal(sendErr)
				}
				if _, sendErr := b.sendKeys(ctx, "secure", "Enter"); sendErr != nil {
					t.Fatal(sendErr)
				}
				deadline := time.Now().Add(2 * time.Second)
				for b.record.Server.matches() && time.Now().Before(deadline) {
					time.Sleep(20 * time.Millisecond)
				}
				err = c.Kill(ctx, "secure")
			}
			if err != nil {
				t.Fatal(err)
			}
			if child.matches() {
				t.Fatal("reparented descendant survived termination")
			}
			if !untouched.matches() || !c.HasSession(ctx, "other") {
				t.Fatal("termination affected another session")
			}
		})
	}
}

func TestOperationsRejectSessionNameReuse(t *testing.T) {
	for _, operation := range []string{"send", "mouse", "capture", "wait"} {
		t.Run(operation, func(t *testing.T) {
			requireUnixSocket(t)
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			c, err := NewClient("", fmt.Sprintf("taimux-operation-id-%d", time.Now().UnixNano()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.KillAll(context.Background()) })
			// Keep the shared server alive so only session identity changes.
			for _, name := range []string{"guard", "same"} {
				if _, err := c.Start(ctx, StartOptions{Name: name, Command: []string{"/bin/sh"}}); err != nil {
					t.Fatal(err)
				}
			}
			work := t.TempDir()
			entered, release := filepath.Join(work, "entered"), filepath.Join(work, "release")
			verb := "capture-pane"
			if operation == "send" || operation == "mouse" {
				verb = "send-keys"
			}
			shim := filepath.Join(work, "tmux-barrier")
			script := "#!/bin/sh\nfor arg do\nif [ \"$arg\" = " + shellQuote(verb) + " ] && mkdir " + shellQuote(entered) + " 2>/dev/null; then\nwhile [ ! -f " + shellQuote(release) + " ]; do sleep 0.01; done\nfi\ndone\nexec " + shellQuote(c.Binary) + " \"$@\"\n"
			if err := os.WriteFile(shim, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			delayed := *c
			delayed.Binary = shim
			done := make(chan error, 1)
			go func() {
				var err error
				switch operation {
				case "send":
					_, err = delayed.Send(ctx, SendOptions{Session: "same", Keys: []string{"echo MUST_NOT_REACH_REPLACEMENT"}, Enter: true})
				case "mouse":
					_, err = delayed.Mouse(ctx, MouseOptions{Session: "same", Action: MouseActionClick, Col: 1, Row: 1})
				case "capture":
					_, err = delayed.Capture(ctx, CaptureOptions{Session: "same"})
				case "wait":
					_, err = delayed.Wait(ctx, WaitOptions{Session: "same", For: 10 * time.Millisecond})
				}
				done <- err
			}()
			t.Cleanup(func() { _ = os.WriteFile(release, []byte("release"), 0600) })
			for {
				if _, err := os.Stat(entered); err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("operation ended before barrier: %v", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := c.Kill(ctx, "same"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Start(ctx, StartOptions{Name: "same", Command: []string{"/bin/sh"}}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(release, []byte("release"), 0600); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("operation followed a replacement session")
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			snap, err := c.Capture(ctx, CaptureOptions{Session: "same"})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(snap.Text, "MUST_NOT_REACH_REPLACEMENT") {
				t.Fatal("input reached replacement session")
			}
		})
	}
}

func TestWatchHelperFailureIsReportedByCLI(t *testing.T) {
	requireUnixSocket(t)
	ctx := context.Background()
	c, err := NewClient("", fmt.Sprintf("taimux-watch-failure-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx) })
	if _, err := c.Start(ctx, StartOptions{Name: "watched", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	buildWatchHelper(t, c)
	args := []string{c.helperBinary, "--socket", c.Socket, "--tmux-bin", c.Binary, "attach", "-w", "watched"}
	ptyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "linux" {
		cmd = exec.CommandContext(ptyCtx, "script", "-q", "-e", "-c", shellJoin(args), "/dev/null")
	} else {
		cmd = exec.CommandContext(ptyCtx, "script", append([]string{"-q", "/dev/null"}, args...)...)
	}
	cmd.Env = append(cleanTmuxEnv(os.Environ()), "TERM=xterm-256color")
	output, err := os.Create(filepath.Join(t.TempDir(), "watch-output"))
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
	for {
		out, _, _ := listTestWatchClients(ctx, c, "watched", "#{client_readonly}")
		if strings.TrimSpace(out) == "1" {
			break
		}
		select {
		case <-finished:
			data, _ := os.ReadFile(output.Name())
			t.Fatalf("watch exited early: %v %q", watchErr, data)
		case <-ptyCtx.Done():
			t.Fatal(ptyCtx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	// Change only this fixture's immutable registry identity after attachment.
	// The helper must reject the old captured ID, retain the session, and fail.
	r, err := c.readRegistry()
	if err != nil {
		t.Fatal(err)
	}
	original := r.Sessions["watched"]
	changed := original
	changed.ID = randomSessionID()
	r.Sessions["watched"] = changed
	if err := c.writeRegistry(r); err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.Sessions["watched"] = original
		if err := c.writeRegistry(r); err != nil {
			t.Error(err)
		}
	}()
	if _, err := in.Write([]byte{11}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
		if watchErr == nil {
			t.Fatal("CLI reported successful exit after helper failure")
		}
	case <-ptyCtx.Done():
		t.Fatal("helper failure did not return to CLI")
	}
	data, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "Emergency termination failed for session watched") || !strings.Contains(text, "identity mismatch") || strings.Contains(text, "was terminated") {
		t.Fatalf("misleading helper failure output: %q", text)
	}
	b := *c
	b.bound = true
	b.record = &original
	if !b.HasSession(ctx, "watched") {
		t.Fatal("failed helper terminated the session")
	}
}
