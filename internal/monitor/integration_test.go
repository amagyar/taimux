package monitor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestMonitorLiveMultiNamespaceRequireWatcherAndKillByID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := time.Now().UnixNano()
	nsA := fmt.Sprintf("taimux-mon-a-%d", suffix)
	nsB := fmt.Sprintf("taimux-mon-b-%d", suffix)

	clientA, err := tmux.NewClient("", nsA)
	if err != nil {
		t.Fatalf("NewClient A: %v", err)
	}
	clientB, err := tmux.NewClient("", nsB)
	if err != nil {
		t.Fatalf("NewClient B: %v", err)
	}
	svcA := app.New(clientA)
	svcB := app.New(clientB)
	t.Cleanup(func() {
		_ = svcA.KillAll(context.Background())
		_ = svcB.KillAll(context.Background())
	})

	// Start a --require-watcher session in nsA and a normal session in nsB.
	sessA, err := svcA.Start(ctx, tmux.StartOptions{
		Name:           "gated",
		Cols:           100,
		Rows:           30,
		WorkDir:        t.TempDir(),
		RequireWatcher: true,
		Command:        []string{"/bin/sh", "-c", "printf '\\033[32mMONITOR_LIVE_OK\\033[0m\\n'; sleep 30"},
	})
	if err != nil {
		t.Fatalf("Start sessA failed: %v", err)
	}
	sessB, err := svcB.Start(ctx, tmux.StartOptions{
		Name:    "worker",
		Cols:    80,
		Rows:    24,
		WorkDir: t.TempDir(),
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start sessB failed: %v", err)
	}

	// Collector with no ExplicitNamespace must discover both nsA and nsB and
	// observe MONITOR_LIVE_OK once the shell prints its greeting.
	collector := NewCollector(CollectorOptions{})
	var (
		snap  BoardSnapshot
		plain string
		vp    PreviewViewport
	)
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap = collector.Collect(ctx, SessionKey{Namespace: nsA, ID: sessA.ID}, true)
		lines, curVP := RenderPreviewLines(snap.Preview, 60, 10, 0, 0)
		vp = curVP
		plain = render.StripANSI(strings.Join(lines, "\n"))
		if strings.Contains(plain, "MONITOR_LIVE_OK") || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	foundA, foundB := false, false
	for _, s := range snap.Sessions {
		if s.Namespace == nsA && s.Info.ID == sessA.ID {
			foundA = true
			if s.Info.Watchers != 0 || !s.Info.RequireWatcher {
				t.Fatalf("expected sessA Watchers=0 RequireWatcher=true, got %+v", s.Info)
			}
		}
		if s.Namespace == nsB && s.Info.ID == sessB.ID {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Fatalf("expected both live namespaces discovered (foundA=%v foundB=%v), sessions=%+v errors=%v", foundA, foundB, snap.Sessions, snap.Errors)
	}
	if !snap.MultiNamespace {
		t.Fatalf("expected MultiNamespace=true when two live namespaces have sessions")
	}

	// Safe preview rendering of the live session contains MONITOR_LIVE_OK.
	if !vp.Clipped {
		t.Fatalf("expected clipped viewport for 60x10 over 100x30, got %+v", vp)
	}
	if !strings.Contains(plain, "MONITOR_LIVE_OK") {
		t.Fatalf("expected live preview to include MONITOR_LIVE_OK, got:\n%s", plain)
	}

	// Passively polling with Collector must NOT satisfy --require-watcher!
	_, execErr := svcA.Exec(ctx, tmux.ExecOptions{Session: "gated", Command: "echo should-fail"})
	var appErr *app.Error
	if !errors.As(execErr, &appErr) || appErr.Code != "no_watcher" {
		t.Fatalf("expected no_watcher while only monitor Collector polls, got %v", execErr)
	}

	// Immutable-ID teardown kills sessA cleanly.
	if err := svcA.KillByID(ctx, "gated", sessA.ID); err != nil {
		t.Fatalf("KillByID sessA failed: %v", err)
	}
	snapAfter := collector.Collect(ctx, SessionKey{Namespace: nsA, ID: sessA.ID}, false)
	for _, s := range snapAfter.Sessions {
		if s.Namespace == nsA && s.Info.ID == sessA.ID {
			t.Fatalf("expected sessA to be gone after KillByID")
		}
	}
}
