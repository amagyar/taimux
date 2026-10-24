package tmux

import (
	"context"
	"fmt"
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
	if !strings.Contains(bindings, "C-k") || !strings.Contains(bindings, "detach-client -E") || !strings.Contains(bindings, "kill-session") {
		t.Fatalf("expected root keytable to bind C-k to detach-client -E ... kill-session, got:\n%s", bindings)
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
