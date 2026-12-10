package monitor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestCollectorMultiNamespaceBadgesJobsAndIsolation(t *testing.T) {
	captured := 0
	c := NewCollector(CollectorOptions{
		DefaultNamespace:    "taimux",
		PerNamespaceTimeout: 500 * time.Millisecond,
	})
	c.discoverNamespaces = func() ([]string, error) {
		return []string{"project-b", "taimux", "slow-ns"}, nil
	}
	c.listNamespace = func(ctx context.Context, ns string) ([]tmux.SessionInfo, error) {
		switch ns {
		case "taimux":
			return []tmux.SessionInfo{
				{ID: "id-full", Name: "agent-full", Protection: "protected", ExecutionMode: "full", Watchers: 1, Cols: 120, Rows: 36},
				{ID: "id-sbx", Name: "agent-sbx", Protection: "protected", ExecutionMode: "native", Watchers: 0, Cols: 120, Rows: 36},
				{ID: "id-unr", Name: "agent-unr", Protection: "unrestricted", ExecutionMode: "native", Watchers: 0, Cols: 80, Rows: 24},
				{ID: "$0", Name: "legacy", Protection: "legacy_unverified", ExecutionMode: "native", Watchers: 0, Cols: 80, Rows: 24},
			}, nil
		case "project-b":
			return []tmux.SessionInfo{
				{ID: "id-b", Name: "api-test", Protection: "unrestricted", ExecutionMode: "native", Watchers: 2, Cols: 100, Rows: 30},
			}, nil
		case "slow-ns":
			return nil, errors.New("container engine unreachable")
		default:
			return nil, nil
		}
	}
	c.sessionJobs = func(ns, id string) ([]app.Job, error) {
		if ns == "taimux" && id == "id-full" {
			return []app.Job{
				{ID: "id-full.done", State: "completed", StartedAt: time.Now().Add(-time.Minute)},
				{ID: "id-full.run", State: "running", Command: "go test ./...", StartedAt: time.Now()},
			}, nil
		}
		return nil, nil
	}
	c.activeRecordingDir = func(ns, id string) (string, error) {
		return "", nil
	}
	c.captureSession = func(ctx context.Context, ns, name string) (*tmux.CaptureResult, error) {
		captured++
		return &tmux.CaptureResult{Session: name, Cols: 120, Rows: 36, Text: "live output " + name}, nil
	}

	snap := c.Collect(context.Background(), SessionKey{Namespace: "taimux", ID: "id-full"}, false)
	if !snap.MultiNamespace {
		t.Fatalf("expected MultiNamespace=true when two namespaces have sessions")
	}
	if len(snap.Sessions) != 5 {
		t.Fatalf("expected 5 sessions across healthy namespaces, got %d", len(snap.Sessions))
	}
	if len(snap.Errors) != 1 {
		t.Fatalf("expected 1 non-fatal error for slow-ns, got %v", snap.Errors)
	}
	if captured != 1 {
		t.Fatalf("expected capture only for selected session, got %d captures", captured)
	}
	if snap.SelectedKey != (SessionKey{Namespace: "taimux", ID: "id-full"}) {
		t.Fatalf("unexpected selected key: %+v", snap.SelectedKey)
	}

	badges := map[string]string{}
	for _, s := range snap.Sessions {
		badges[s.Info.Name] = s.Badge
		if s.Info.Name == "agent-full" {
			if s.ActiveJob == nil || s.ActiveJob.ID != "id-full.run" {
				t.Fatalf("expected active running job id-full.run, got %+v", s.ActiveJob)
			}
			if s.Info.Watchers != 1 {
				t.Fatalf("expected watcher count 1, got %d", s.Info.Watchers)
			}
		}
	}
	want := map[string]string{
		"agent-full": "FULL",
		"agent-sbx":  "SANDBOXED",
		"agent-unr":  "UNRESTRICTED",
		"legacy":     "LEGACY",
		"api-test":   "UNRESTRICTED",
	}
	for name, wantBadge := range want {
		if badges[name] != wantBadge {
			t.Errorf("session %s badge = %q, want %q", name, badges[name], wantBadge)
		}
	}
}

func TestCollectorExplicitNamespaceDisablesMultiNamespace(t *testing.T) {
	c := NewCollector(CollectorOptions{ExplicitNamespace: "project-b"})
	c.discoverNamespaces = func() ([]string, error) {
		t.Fatal("discoverNamespaces should not be called when ExplicitNamespace is set")
		return nil, nil
	}
	c.listNamespace = func(ctx context.Context, ns string) ([]tmux.SessionInfo, error) {
		if ns != "project-b" {
			t.Fatalf("unexpected namespace poll: %s", ns)
		}
		return []tmux.SessionInfo{{ID: "id-b", Name: "api-test", Protection: "unrestricted"}}, nil
	}
	c.sessionJobs = func(string, string) ([]app.Job, error) { return nil, nil }
	c.activeRecordingDir = func(string, string) (string, error) { return "", nil }
	c.captureSession = func(ctx context.Context, ns, name string) (*tmux.CaptureResult, error) {
		return &tmux.CaptureResult{Session: name, Text: "ok"}, nil
	}

	snap := c.Collect(context.Background(), SessionKey{}, false)
	if snap.MultiNamespace {
		t.Fatalf("expected MultiNamespace=false for explicit namespace")
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].Namespace != "project-b" {
		t.Fatalf("unexpected sessions: %+v", snap.Sessions)
	}
}

func TestCollectorEventsBestAvailableAndTransientExit(t *testing.T) {
	exit0 := 0
	c := NewCollector(CollectorOptions{ExplicitNamespace: "taimux"})
	c.listNamespace = func(ctx context.Context, ns string) ([]tmux.SessionInfo, error) {
		return []tmux.SessionInfo{
			{ID: "rec-id", Name: "recorded", Protection: "protected"},
			{ID: "plain-id", Name: "unrecorded", Protection: "unrestricted"},
		}, nil
	}
	c.sessionJobs = func(string, string) ([]app.Job, error) { return nil, nil }
	c.activeRecordingDir = func(ns, id string) (string, error) {
		if id == "rec-id" {
			return "/tmp/rec-run", nil
		}
		return "", nil
	}
	c.readRecordingEvents = func(runDir string) ([]recorder.Event, error) {
		return []recorder.Event{
			{Seq: 1, Timestamp: "2026-12-08T15:00:00Z", Type: "exec", Summary: "go test", ExitCode: &exit0, DurationMs: 420},
		}, nil
	}
	c.sessionEvents = func(ns, id string) ([]app.Event, error) {
		return []app.Event{
			{Seq: 1, SessionID: id, Type: "start", Time: time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)},
			{Seq: 2, SessionID: id, Type: "exec", JobID: "j1", Time: time.Date(2026, 12, 8, 15, 0, 5, 0, time.UTC)},
		}, nil
	}
	c.captureSession = func(ctx context.Context, ns, name string) (*tmux.CaptureResult, error) {
		if name == "unrecorded" {
			return nil, errors.New("session ended between ticks")
		}
		return &tmux.CaptureResult{Session: name, Text: "ok"}, nil
	}

	// Recorded session uses recording events.
	snapRec := c.Collect(context.Background(), SessionKey{Namespace: "taimux", ID: "rec-id"}, true)
	if !snapRec.EventsFromRecording || len(snapRec.Events) != 1 || snapRec.Events[0].Summary != "go test" {
		t.Fatalf("expected recording events, got fromRec=%v events=%+v", snapRec.EventsFromRecording, snapRec.Events)
	}

	// Unrecorded session falls back to controller actions.jsonl and survives transient capture error.
	snapPlain := c.Collect(context.Background(), SessionKey{Namespace: "taimux", ID: "plain-id"}, true)
	if snapPlain.EventsFromRecording || len(snapPlain.Events) != 2 || snapPlain.Events[1].Type != "exec" {
		t.Fatalf("expected fallback lifecycle events, got fromRec=%v events=%+v", snapPlain.EventsFromRecording, snapPlain.Events)
	}
	if snapPlain.PreviewErr == "" {
		t.Fatalf("expected transient capture error to be surfaced in PreviewErr")
	}

	// Disappeared selection falls back cleanly to first available session.
	snapFallback := c.Collect(context.Background(), SessionKey{Namespace: "taimux", ID: "gone-id"}, false)
	if snapFallback.SelectedKey.ID != "rec-id" {
		t.Fatalf("expected fallback selection to first session rec-id, got %+v", snapFallback.SelectedKey)
	}
}
