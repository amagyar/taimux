package tmux

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func requireUnixSocket(t *testing.T) {
	t.Helper()
	sockPath := filepath.Join("/tmp", fmt.Sprintf("taimux-sock-check-%d.sock", time.Now().UnixNano()))
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("unix domain socket bind not permitted in current environment: %v", err)
	}
	defer ln.Close()
	c, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("unix domain socket connect not permitted in current environment: %v", err)
	}
	_ = c.Close()
}

func TestCheckVersionString(t *testing.T) {
	valid := []string{"tmux 3.2", "tmux 3.2a", "tmux 3.4", "tmux 3.8", "tmux next-3.5", "tmux 4.0"}
	for _, v := range valid {
		if err := CheckVersionString(v); err != nil {
			t.Errorf("expected %q to be valid, got %v", v, err)
		}
	}

	invalid := []string{"tmux 3.1c", "tmux 2.9a", "tmux 1.8", "unknown"}
	for _, v := range invalid {
		if err := CheckVersionString(v); err == nil {
			t.Errorf("expected %q to be rejected, but got nil error", v)
		}
	}
}

func TestResolveBinary(t *testing.T) {
	bin, ver, err := ResolveBinary("")
	if err != nil {
		t.Fatalf("ResolveBinary failed: %v", err)
	}
	if bin == "" || !strings.Contains(ver, "tmux") {
		t.Fatalf("unexpected ResolveBinary result: bin=%q ver=%q", bin, ver)
	}

	if _, _, err := ResolveBinary("/nonexistent/path/to/tmux"); err == nil {
		t.Fatalf("expected error for nonexistent binary path")
	}
}

func TestSessionLifecycleAndManualGeometry(t *testing.T) {
	requireUnixSocket(t)
	cleanupStaleTestSockets()
	socket := fmt.Sprintf("taimux-test-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	// 1. Initially empty list
	initial, err := client.List(ctx)
	if err != nil {
		t.Fatalf("initial List failed: %v", err)
	}
	if len(initial) != 0 {
		t.Fatalf("expected 0 sessions initially, got %d", len(initial))
	}

	// 2. Start a session with custom geometry (100x30)
	info, err := client.Start(ctx, StartOptions{
		Name:    "app",
		Cols:    100,
		Rows:    30,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if info.Name != "app" || info.Cols != 100 || info.Rows != 30 {
		t.Fatalf("unexpected SessionInfo: %+v", info)
	}

	// 3. Reject duplicate session name
	if _, err := client.Start(ctx, StartOptions{Name: "app"}); err == nil {
		t.Fatalf("expected error when starting duplicate session name")
	}

	// 4. Verify window-size manual option is set on the window
	stdout, stderr, err := client.run(ctx, false, "show-options", "-w", "-t", "=app:", "-v", "window-size")
	if err != nil {
		t.Fatalf("show-options window-size failed: %v (%s)", err, stderr)
	}
	if strings.TrimSpace(stdout) != "manual" {
		t.Fatalf("expected window-size=manual, got %q", strings.TrimSpace(stdout))
	}

	// 5. List active sessions
	sessions, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(sessions) != 1 || sessions[0].Name != "app" || sessions[0].Cols != 100 || sessions[0].Rows != 30 {
		t.Fatalf("unexpected sessions list: %+v", sessions)
	}

	// 6. Kill specific session
	if err := client.Kill(ctx, "app"); err != nil {
		t.Fatalf("Kill failed: %v", err)
	}
	afterKill, err := client.List(ctx)
	if err != nil {
		t.Fatalf("List after Kill failed: %v", err)
	}
	if len(afterKill) != 0 {
		t.Fatalf("expected 0 sessions after Kill, got %d", len(afterKill))
	}

	// 7. Killing a session that does not exist (or when server is not running) returns a clean "no session named ..." error
	err = client.Kill(ctx, "app")
	if err == nil || err.Error() != `no session named "app"` {
		t.Fatalf("expected clean 'no session named \"app\"' error, got: %v", err)
	}
}

func cleanupStaleTestSockets() {
	matches, _ := filepath.Glob("/private/tmp/tmux-*/taimux-*")
	for _, sockPath := range matches {
		base := filepath.Base(sockPath)
		if base == "taimux" {
			continue
		}
		info, err := os.Stat(sockPath)
		if err != nil || time.Since(info.ModTime()) < 5*time.Minute {
			continue
		}
		if strings.HasPrefix(base, "taimux-ro-test") ||
			strings.HasPrefix(base, "taimux-probe") ||
			strings.HasPrefix(base, "taimux-test-") ||
			strings.HasPrefix(base, "taimux-watch-") {
			if c, err := NewClient("", base); err == nil {
				_ = c.KillAll(context.Background())
			}
		}
	}
}
