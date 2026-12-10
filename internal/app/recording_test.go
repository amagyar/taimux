package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestServiceRecordingTransactionalRollback(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	badRoot := t.TempDir()
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-app-rec-rb-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Failing directory init rolls back the newly created tmux session.
	if err := os.WriteFile(filepath.Join(badRoot, "runs"), []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Recording.Enabled = true
	cfg.Recording.OutputDir = badRoot
	svc := NewWithConfig(client, cfg)
	t.Cleanup(func() { _ = svc.KillAll(ctx) })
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
	svc2.spawnSampler = func(_, _, _, _, _ string, _ int, _ config.ScreenshotConfig) (int, error) {
		return 0, fmt.Errorf("simulated sampler launch failure")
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
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	workDir := t.TempDir()
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-app-rec-life-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Recording.Enabled = true
	cfg.Recording.OutputDir = root
	cfg.Recording.IntervalMs = 200
	svc := NewWithConfig(client, cfg)
	t.Cleanup(func() { _ = svc.KillAll(ctx) })

	info, err := svc.Start(ctx, tmux.StartOptions{
		Name:    "dev",
		Cols:    80,
		Rows:    24,
		WorkDir: workDir,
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
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-app-rec-reuse-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Recording.Enabled = true
	cfg.Recording.OutputDir = root
	cfg.Recording.IntervalMs = 30
	svc := NewWithConfig(client, cfg)
	t.Cleanup(func() { _ = svc.KillAll(ctx) })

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

func TestServiceKillAndRollbackLeaveNoLateWrites(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-app-rec-join-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Rapid start/kill with fast sampler leaves no late writes after Kill returns.
	cfg := config.Default()
	cfg.Recording.Enabled = true
	cfg.Recording.OutputDir = root
	cfg.Recording.IntervalMs = 15
	svc := NewWithConfig(client, cfg)
	t.Cleanup(func() { _ = svc.KillAll(ctx) })

	info, err := svc.Start(ctx, tmux.StartOptions{
		Name:    "rapid-kill",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Kill(ctx, "rapid-kill"); err != nil {
		t.Fatal(err)
	}

	eventsAfterKill, err := os.ReadFile(filepath.Join(info.RecordingDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	framesAfterKill, err := os.ReadDir(filepath.Join(info.RecordingDir, "frames"))
	if err != nil {
		t.Fatal(err)
	}

	// Sleep several sampler intervals and confirm nothing else was written.
	time.Sleep(100 * time.Millisecond)

	eventsLater, err := os.ReadFile(filepath.Join(info.RecordingDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(eventsLater) != string(eventsAfterKill) {
		t.Fatalf("sampler wrote late events after Kill returned:\nbefore:\n%s\nafter:\n%s", eventsAfterKill, eventsLater)
	}
	framesLater, err := os.ReadDir(filepath.Join(info.RecordingDir, "frames"))
	if err != nil {
		t.Fatal(err)
	}
	if len(framesLater) != len(framesAfterKill) {
		t.Fatalf("sampler wrote late frames after Kill returned: before=%d after=%d", len(framesAfterKill), len(framesLater))
	}
	if err := os.RemoveAll(info.RecordingDir); err != nil {
		t.Fatalf("RemoveAll after Kill failed (stray writer?): %v", err)
	}

	// 2. EmergencyKill also stops and joins the sampler.
	emInfo, err := svc.Start(ctx, tmux.StartOptions{
		Name:    "rapid-emkill",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.EmergencyKill(ctx, emInfo.Name, emInfo.ID); err != nil {
		t.Fatal(err)
	}
	emEventsAfter, err := os.ReadFile(filepath.Join(emInfo.RecordingDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	emEventsLater, err := os.ReadFile(filepath.Join(emInfo.RecordingDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(emEventsLater) != string(emEventsAfter) {
		t.Fatalf("sampler wrote late events after EmergencyKill returned")
	}

	// 3. Startup rollback stops an already-started sampler before CleanupPartialRun.
	rbRoot := t.TempDir()
	rbCfg := cfg
	rbCfg.Recording.OutputDir = rbRoot
	rbSvc := NewWithConfig(client, rbCfg)
	var startedRecDir string
	rbSvc.spawnSampler = func(sock, tmuxBin, session, sessionID, recDir string, intervalMs int, shotCfg config.ScreenshotConfig) (int, error) {
		startedRecDir = recDir
		pid, startErr := recorder.StartBackgroundSamplerForRun(sock, tmuxBin, session, sessionID, recDir, intervalMs, shotCfg)
		if startErr != nil {
			return pid, startErr
		}
		return pid, fmt.Errorf("simulated post-spawn failure")
	}
	if _, err := rbSvc.Start(ctx, tmux.StartOptions{
		Name:    "rb-started-sampler",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	}); err == nil {
		t.Fatal("expected Start to fail on simulated post-spawn failure")
	}
	if startedRecDir == "" {
		t.Fatal("expected spawnSampler to be invoked")
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(startedRecDir); !os.IsNotExist(err) {
		t.Fatalf("expected rolled-back run directory %s to stay removed, got err=%v", startedRecDir, err)
	}
	if err := os.RemoveAll(rbRoot); err != nil {
		t.Fatalf("RemoveAll on rollback root failed: %v", err)
	}

	// 4. Non-zero SamplerPID is persisted in recording.json, and KillAll stops/joins samplers.
	pidRoot := t.TempDir()
	pidCfg := cfg
	pidCfg.Recording.OutputDir = pidRoot
	pidSvc := NewWithConfig(client, pidCfg)
	const mockSamplerPID = 99999999
	pidSvc.spawnSampler = func(sock, tmuxBin, session, sessionID, recDir string, intervalMs int, shotCfg config.ScreenshotConfig) (int, error) {
		if _, err := recorder.StartBackgroundSamplerForRun(sock, tmuxBin, session, sessionID, recDir, intervalMs, shotCfg); err != nil {
			return 0, err
		}
		return mockSamplerPID, nil
	}
	pidInfo, err := pidSvc.Start(ctx, tmux.StartOptions{
		Name:    "pid-persist-killall",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rtDir, err := existingRuntimeDir(socket, pidInfo.ID)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := loadRecordingBinding(rtDir)
	if err != nil || binding == nil {
		t.Fatalf("loadRecordingBinding failed: binding=%+v err=%v", binding, err)
	}
	if binding.SamplerPID != mockSamplerPID {
		t.Fatalf("expected persisted SamplerPID=%d, got %d", mockSamplerPID, binding.SamplerPID)
	}
	if err := pidSvc.KillAll(ctx); err != nil {
		t.Fatal(err)
	}
	kaEventsAfter, err := os.ReadFile(filepath.Join(pidInfo.RecordingDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	kaEventsLater, err := os.ReadFile(filepath.Join(pidInfo.RecordingDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(kaEventsLater) != string(kaEventsAfter) {
		t.Fatalf("sampler wrote late events after KillAll returned")
	}
}

func TestFormatSendSummaryIncludesFlags(t *testing.T) {
	txt := "hello"
	summary := formatSendSummary(tmux.SendOptions{
		Text:        &txt,
		Enter:       true,
		EnterDelay:  200 * time.Millisecond,
		Settle:      250 * time.Millisecond,
		WaitFor:     "ready",
		WaitForNew:  "prompt",
		WaitForGone: "spinner",
	})
	for _, want := range []string{`text "hello"`, "enter", "enter-delay=200ms", "settle=250ms", `wait-for="ready"`, `wait-for-new="prompt"`, `wait-for-gone="spinner"`} {
		if !strings.Contains(summary, want) {
			t.Fatalf("expected formatSendSummary to contain %q, got %q", want, summary)
		}
	}
}
