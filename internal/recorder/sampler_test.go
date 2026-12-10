package recorder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
	"golang.org/x/sys/unix"
)

func TestStopSamplerBlocksUntilInFlightSnapshotCompletes(t *testing.T) {
	root := t.TempDir()
	rec, err := InitRun(root, InitOptions{
		Namespace:  "test-ns",
		SessionID:  "$1",
		Session:    "demo",
		Cols:       40,
		Rows:       10,
		IntervalMs: 10,
	})
	if err != nil {
		t.Fatal(err)
	}

	inFlight := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	startInProcessSampler(rec.Dir, SamplerOptions{
		Recorder:   rec,
		Session:    "demo",
		SessionID:  "$1",
		Interval:   10 * time.Millisecond,
		Screenshot: config.Default().Screenshot,
		SnapshotFunc: func(_ context.Context) (*tmux.CaptureResult, error) {
			n := calls.Add(1)
			if n == 1 {
				close(inFlight)
				<-release
			}
			return &tmux.CaptureResult{
				Session:       "demo",
				Cols:          40,
				Rows:          10,
				CursorX:       0,
				CursorY:       0,
				CursorVisible: true,
				ANSI:          "frame-in-flight",
			}, nil
		},
	})

	select {
	case <-inFlight:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight snapshot to begin")
	}

	stopDone := make(chan error, 1)
	go func() {
		stopDone <- StopSampler(context.Background(), rec.Dir, 0)
	}()

	select {
	case err := <-stopDone:
		t.Fatalf("StopSampler returned before in-flight snapshot completed: %v", err)
	case <-time.After(60 * time.Millisecond):
	}

	close(release)

	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("StopSampler failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for StopSampler to join")
	}

	eventsBefore, err := rec.ReadEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(eventsBefore) != 1 || eventsBefore[0].Type != "frame" {
		t.Fatalf("expected 1 committed frame event after join, got %+v", eventsBefore)
	}

	// Verify no further sampling or writes occur after StopSampler returns.
	time.Sleep(60 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected no further SnapshotFunc calls after StopSampler, got %d", got)
	}
	eventsAfter, err := rec.ReadEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(eventsAfter) != len(eventsBefore) {
		t.Fatalf("unexpected writes after StopSampler: before=%d after=%d", len(eventsBefore), len(eventsAfter))
	}
}

func TestStartBackgroundSamplerForRunDetachesWithSetsid(t *testing.T) {
	root := t.TempDir()
	rec, err := InitRun(root, InitOptions{
		Namespace:  "test-ns",
		SessionID:  "$2",
		Session:    "detached",
		Cols:       80,
		Rows:       24,
		IntervalMs: 50,
	})
	if err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(t.TempDir(), "fake-taimux")
	script := "#!/bin/sh\ntrap 'kill $child 2>/dev/null; exit 0' TERM\nsleep 30 &\nchild=$!\nwait $child\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origExe := samplerExecutable
	samplerExecutable = func() (string, error) { return scriptPath, nil }
	t.Cleanup(func() { samplerExecutable = origExe })

	pid, err := StartBackgroundSamplerForRun("test-ns", "", "detached", "$2", rec.Dir, 50, config.Default().Screenshot)
	if err != nil {
		t.Fatalf("StartBackgroundSamplerForRun failed: %v", err)
	}
	t.Cleanup(func() {
		_ = StopSampler(context.Background(), rec.Dir, pid)
	})
	if pid <= 0 {
		t.Fatalf("expected spawned daemon PID > 0, got %d", pid)
	}

	sid, err := unix.Getsid(pid)
	if err != nil {
		t.Fatalf("Getsid(%d) failed: %v", pid, err)
	}
	ownSID, err := unix.Getsid(os.Getpid())
	if err != nil {
		t.Fatalf("Getsid(self) failed: %v", err)
	}
	if sid != pid {
		t.Fatalf("expected spawned daemon to lead its own session (SID == PID), got SID=%d PID=%d", sid, pid)
	}
	if sid == ownSID {
		t.Fatalf("expected spawned daemon SID (%d) to differ from parent SID (%d)", sid, ownSID)
	}

	if err := StopSampler(context.Background(), rec.Dir, pid); err != nil {
		t.Fatalf("StopSampler failed for detached daemon pid=%d: %v", pid, err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("expected detached daemon pid=%d to have exited, got Kill(0) err=%v", pid, err)
	}
}

func TestSamplerLogsSessionExitOnDeadKeptPane(t *testing.T) {
	root := t.TempDir()
	rec, err := InitRun(root, InitOptions{
		Namespace:  "test-ns",
		SessionID:  "$3",
		Session:    "kept",
		Cols:       40,
		Rows:       10,
		IntervalMs: 10,
	})
	if err != nil {
		t.Fatal(err)
	}

	exitCode := 7
	var calls atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err = RunSampler(ctx, SamplerOptions{
		Recorder:   rec,
		Session:    "kept",
		SessionID:  "$3",
		Interval:   10 * time.Millisecond,
		Screenshot: config.Default().Screenshot,
		SnapshotFunc: func(_ context.Context) (*tmux.CaptureResult, error) {
			n := calls.Add(1)
			if n == 1 {
				return &tmux.CaptureResult{
					Session:       "kept",
					Cols:          40,
					Rows:          10,
					CursorVisible: true,
					ANSI:          "running",
					Text:          "running",
				}, nil
			}
			return &tmux.CaptureResult{
				Session:       "kept",
				Cols:          40,
				Rows:          10,
				CursorVisible: false,
				ANSI:          "boom",
				Text:          "boom",
				PaneDead:      true,
				ExitCode:      &exitCode,
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("RunSampler returned error: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected sampler to stop immediately after dead pane, got %d calls", calls.Load())
	}
	events, err := rec.ReadEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 2 {
		t.Fatalf("expected frame and session_exit events, got %+v", events)
	}
	last := events[len(events)-1]
	if last.Type != "session_exit" {
		t.Fatalf("expected last event to be session_exit, got %+v", last)
	}
	if last.ExitCode == nil || *last.ExitCode != 7 {
		t.Fatalf("expected session_exit ExitCode=7, got %+v", last.ExitCode)
	}
}
