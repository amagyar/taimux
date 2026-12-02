package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/recorder"
	"github.com/adev/taimux/internal/tmux"
)

func TestServiceRecordingTransactionalRollback(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-app-rec-rb-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	// 1. Failing directory init rolls back the newly created tmux session.
	badRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(badRoot, "runs"), []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Recording.Enabled = true
	cfg.Recording.OutputDir = badRoot
	svc := NewWithConfig(client, cfg)
	if _, err := svc.Start(ctx, tmux.StartOptions{Name: "rb-dir", Command: []string{"/bin/sh"}}); err == nil {
		t.Fatal("expected Start to fail when recording init fails")
	}
	if client.HasSession(ctx, "rb-dir") {
		t.Fatal("Start did not roll back newly created session after recording init failure")
	}

	// 2. Failing sampler spawn rolls back session and ONLY the newly allocated partial run,
	// preserving any pre-existing run in the same output root.
	goodRoot := t.TempDir()
	prior, err := recorder.InitRun(goodRoot, recorder.InitOptions{
		Namespace: socket,
		Session:   "rb-sampler",
		Cols:      80,
		Rows:      24,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prior.RecordSnapshot("start", "prior-run", nil, 0, nil, cfg.Screenshot); err != nil {
		t.Fatal(err)
	}

	cfg.Recording.OutputDir = goodRoot
	svc2 := NewWithConfig(client, cfg)
	svc2.spawnSampler = func(_, _, _, _, _ string, _ int, _ config.ScreenshotConfig) error {
		return fmt.Errorf("simulated sampler launch failure")
	}
	if _, err := svc2.Start(ctx, tmux.StartOptions{Name: "rb-sampler", Command: []string{"/bin/sh"}}); err == nil {
		t.Fatal("expected Start to fail when sampler spawn fails")
	}
	if client.HasSession(ctx, "rb-sampler") {
		t.Fatal("Start did not roll back newly created session after sampler spawn failure")
	}
	entries, err := os.ReadDir(filepath.Join(goodRoot, "runs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != prior.Meta.RunID {
		t.Fatalf("expected only prior run %s to remain after rollback, got %v", prior.Meta.RunID, entries)
	}
}

func TestServiceRecordingLifecycleAndHealthReporting(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-app-rec-life-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	root := t.TempDir()
	cfg := config.Default()
	cfg.Recording.Enabled = true
	cfg.Recording.OutputDir = root
	cfg.Recording.IntervalMs = 200
	svc := NewWithConfig(client, cfg)

	info, err := svc.Start(ctx, tmux.StartOptions{
		Name:    "dev",
		Cols:    80,
		Rows:    24,
		WorkDir: t.TempDir(),
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.RecordingRunID == "" || info.RecordingDir == "" {
		t.Fatalf("expected recording metadata on Start result, got: %+v", info)
	}

	// Submit a job and poll Status/Output multiple times: must record exec once and job_completed once.
	job, err := svc.Submit(ctx, SubmitOptions{Session: "dev", Command: "echo JOB_OK"})
	if err != nil {
		t.Fatal(err)
	}
	doneJob, err := svc.WaitJob(ctx, job.ID, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if doneJob.State != "completed" || doneJob.ExitCode == nil || *doneJob.ExitCode != 0 {
		t.Fatalf("unexpected job completion: %+v", doneJob)
	}
	// Repeated observations must not duplicate recorded events.
	for range 3 {
		if _, err := svc.Status(ctx, job.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Output(ctx, job.ID, OutputOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	text := "echo SEND_OK"
	if _, err := svc.Send(ctx, tmux.SendOptions{Session: "dev", Text: &text, Enter: true, Settle: 100 * time.Millisecond, Timeout: 3 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Mouse(ctx, tmux.MouseOptions{Session: "dev", Action: tmux.MouseActionClick, Button: tmux.MouseButtonLeft, Col: 1, Row: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Wait(ctx, tmux.WaitOptions{Session: "dev", For: 20 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "dev"}); err != nil {
		t.Fatal(err)
	}

	rec, err := recorder.OpenSession(info.RecordingDir)
	if err != nil {
		t.Fatal(err)
	}
	events, err := rec.ReadEvents()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	var execJobID, completedJobID string
	for _, ev := range events {
		counts[ev.Type]++
		if ev.Type == "exec" {
			execJobID = ev.JobID
		}
		if ev.Type == "job_completed" {
			completedJobID = ev.JobID
		}
	}
	for _, wantType := range []string{"start", "exec", "job_completed", "send", "click", "wait", "capture"} {
		if counts[wantType] != 1 {
			t.Fatalf("expected exactly 1 %q event, got %d (all counts: %v)", wantType, counts[wantType], counts)
		}
	}
	if execJobID != job.ID || completedJobID != job.ID {
		t.Fatalf("job correlation mismatch: exec=%q completed=%q want=%q", execJobID, completedJobID, job.ID)
	}

	// Recording health error must surface on Capture without erasing real capture output.
	if err := os.Remove(filepath.Join(info.RecordingDir, "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "escape"), filepath.Join(info.RecordingDir, "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	capRes, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "dev"})
	if err != nil {
		t.Fatalf("Capture should preserve real execution outcome when recording writer fails, got err: %v", err)
	}
	if capRes == nil || capRes.RecordingError == "" {
		t.Fatalf("expected RecordingError to be surfaced on CaptureResult, got: %+v", capRes)
	}

	if err := svc.Kill(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
}

func TestSamplerStopsOnRapidKillAndNameReuse(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-app-rec-reuse-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	root := t.TempDir()
	cfg := config.Default()
	cfg.Recording.Enabled = true
	cfg.Recording.OutputDir = root
	cfg.Recording.IntervalMs = 30
	svc := NewWithConfig(client, cfg)

	first, err := svc.Start(ctx, tmux.StartOptions{Name: "reuse", Command: []string{"/bin/sh"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Kill(ctx, "reuse"); err != nil {
		t.Fatal(err)
	}
	// Immediately start a new incarnation with the exact same display name.
	second, err := svc.Start(ctx, tmux.StartOptions{Name: "reuse", Command: []string{"/bin/sh"}})
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID || second.RecordingRunID == first.RecordingRunID {
		t.Fatalf("expected distinct session and run IDs on restart: first=%+v second=%+v", first, second)
	}

	// Mutate the second session and wait several sampler ticks.
	if _, err := svc.Exec(ctx, tmux.ExecOptions{Session: "reuse", Command: "echo SECOND_INCARNATION_ONLY", Timeout: 5 * time.Second}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)

	firstRec, err := recorder.OpenSession(first.RecordingDir)
	if err != nil {
		t.Fatal(err)
	}
	firstEvents, err := firstRec.ReadEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range firstEvents {
		if ev.Summary == "echo SECOND_INCARNATION_ONLY" {
			t.Fatalf("first run received event from second incarnation: %+v", ev)
		}
	}
	if err := svc.Kill(ctx, "reuse"); err != nil {
		t.Fatal(err)
	}
}
