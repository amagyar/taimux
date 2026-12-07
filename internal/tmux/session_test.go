package tmux

import (
	"context"
	"fmt"
	"net"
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

func TestStartKeepRemainOnExitAndListDeadStatus(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-keep-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	// Start a live session alongside a --keep exiting session.
	if _, err := client.Start(ctx, StartOptions{
		Name:    "alive",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	}); err != nil {
		t.Fatalf("Start alive failed: %v", err)
	}

	if _, err := client.Start(ctx, StartOptions{
		Name:    "boom",
		Cols:    80,
		Rows:    24,
		Keep:    true,
		Command: []string{"/bin/sh", "-c", "echo boom; exit 7"},
	}); err != nil {
		t.Fatalf("Start boom --keep failed: %v", err)
	}

	// Poll List until the kept pane exits with status 7.
	deadline := time.Now().Add(5 * time.Second)
	var boomInfo *SessionInfo
	var aliveInfo *SessionInfo
	for time.Now().Before(deadline) {
		sessions, err := client.List(ctx)
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		boomInfo, aliveInfo = nil, nil
		for i := range sessions {
			if sessions[i].Name == "boom" {
				boomInfo = &sessions[i]
			} else if sessions[i].Name == "alive" {
				aliveInfo = &sessions[i]
			}
		}
		if boomInfo != nil && boomInfo.PaneDead {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if boomInfo == nil {
		t.Fatalf("expected kept session 'boom' to remain listed after exit")
	}
	if !boomInfo.PaneDead || boomInfo.ExitCode == nil || *boomInfo.ExitCode != 7 {
		t.Fatalf("expected boom to report PaneDead=true ExitCode=7, got PaneDead=%v ExitCode=%v", boomInfo.PaneDead, boomInfo.ExitCode)
	}
	if aliveInfo == nil || aliveInfo.PaneDead || aliveInfo.ExitCode != nil {
		t.Fatalf("expected alive session to omit dead/exit state, got %+v", aliveInfo)
	}

	// Verify final screen still contains "boom".
	capRes, err := client.Capture(ctx, CaptureOptions{Session: "boom"})
	if err != nil {
		t.Fatalf("Capture dead kept session failed: %v", err)
	}
	if !strings.Contains(capRes.Text, "boom") {
		t.Fatalf("expected captured text to contain 'boom', got %q", capRes.Text)
	}

	// Verify Kill removes the dead session cleanly.
	if err := client.Kill(ctx, "boom"); err != nil {
		t.Fatalf("Kill dead session failed: %v", err)
	}
	if client.HasSession(ctx, "boom") {
		t.Fatalf("expected dead session 'boom' to be removed after Kill")
	}
}

func TestClientResizePreservesManualGeometry(t *testing.T) {
	requireUnixSocket(t)
	socket := fmt.Sprintf("taimux-resize-%d", time.Now().UnixNano())
	client, err := NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	if _, err := client.Start(ctx, StartOptions{
		Name:    "app",
		Cols:    100,
		Rows:    30,
		Command: []string{"/bin/sh"},
	}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Reject out-of-bounds dimensions.
	if _, err := client.Resize(ctx, "app", 0, 24); err == nil {
		t.Fatalf("expected cols=0 to be rejected")
	}
	if _, err := client.Resize(ctx, "app", 80, 999); err == nil {
		t.Fatalf("expected rows=999 to be rejected")
	}

	updated, err := client.Resize(ctx, "app", 80, 24)
	if err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	if updated.Cols != 80 || updated.Rows != 24 {
		t.Fatalf("expected updated 80x24, got %+v", updated)
	}

	wsOut, _, err := client.run(ctx, false, "show-options", "-w", "-t", "=app:", "-v", "window-size")
	if err != nil || strings.TrimSpace(wsOut) != "manual" {
		t.Fatalf("expected window-size=manual after Resize, got %q (err=%v)", wsOut, err)
	}

	capRes, err := client.Capture(ctx, CaptureOptions{Session: "app"})
	if err != nil {
		t.Fatalf("Capture after Resize failed: %v", err)
	}
	if capRes.Cols != 80 || capRes.Rows != 24 {
		t.Fatalf("expected capture to report 80x24, got %dx%d", capRes.Cols, capRes.Rows)
	}
}
