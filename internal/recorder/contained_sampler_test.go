package recorder_test

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/sandbox"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestSamplerFollowsContainedEnvironmentAndExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	policy, required := sandbox.ConformancePolicyFromEnv()
	adapter, _, err := sandbox.ResolveFullEngine(ctx, policy, runtime.GOOS, sandbox.OSCommandRunner{}, sandbox.DefaultCapabilityMatrix)
	if err != nil {
		if required {
			t.Fatalf("required full-containment engine %q unavailable on %s: %v", policy.Engine, runtime.GOOS, err)
		}
		t.Skipf("%s unavailable on %s: %v", policy.Engine, runtime.GOOS, err)
	}
	policy.Engine = adapter.Engine
	if _, err := sandbox.ResolveAndProbeImage(ctx, adapter, policy.EffectiveImage(), nil); err != nil {
		if required {
			t.Fatalf("required conformance image %q unavailable on %s/%s: %v", policy.EffectiveImage(), adapter.Engine, runtime.GOOS, err)
		}
		t.Skipf("image unavailable: %v", err)
	}

	workDir, err := os.MkdirTemp("/tmp", "tmx-rec-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })
	policy.WorkDir = workDir

	socket := fmt.Sprintf("taimux-rec-cont-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(context.Background()) })

	info, err := client.Start(ctx, tmux.StartOptions{
		Name:          "recbox",
		Cols:          80,
		Rows:          24,
		WorkDir:       workDir,
		SandboxPolicy: policy,
	})
	if err != nil {
		t.Fatalf("Start contained session failed: %v", err)
	}

	recDir := t.TempDir()
	rec, err := recorder.InitRun(recDir, recorder.InitOptions{
		Session:    "recbox",
		SessionID:  info.ID,
		Namespace:  socket,
		Cols:       80,
		Rows:       24,
		IntervalMs: 150,
	})
	if err != nil {
		t.Fatalf("InitRun failed: %v", err)
	}

	samplerDone := make(chan error, 1)
	go func() {
		samplerDone <- recorder.RunSampler(ctx, recorder.SamplerOptions{
			Client:     client,
			Recorder:   rec,
			Session:    "recbox",
			SessionID:  info.ID,
			Interval:   150 * time.Millisecond,
			Screenshot: config.Default().Screenshot,
		})
	}()

	text := "echo RECORDED_IN_CONTAINER"
	if _, err := client.Send(ctx, tmux.SendOptions{
		Session: "recbox",
		Text:    &text,
		Enter:   true,
		WaitFor: "RECORDED_IN_CONTAINER",
		Timeout: 10 * time.Second,
	}); err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	// Wait briefly for sampler to capture at least one frame on the host.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		events, err := rec.ReadEvents()
		if err == nil && len(events) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Terminate the contained session; sampler must detect exit and stop.
	if err := client.Kill(ctx, "recbox"); err != nil {
		t.Fatalf("Kill contained session failed: %v", err)
	}

	select {
	case err := <-samplerDone:
		if err != nil {
			t.Fatalf("RunSampler returned error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("RunSampler did not stop after contained session termination")
	}

	events, err := rec.ReadEvents()
	if err != nil {
		t.Fatalf("ReadEvents failed: %v", err)
	}
	hasFrame := false
	hasExit := false
	for _, ev := range events {
		if ev.Type == "frame" && ev.Frame != "" {
			hasFrame = true
		}
		if ev.Type == "session_exit" {
			hasExit = true
		}
	}
	if !hasFrame {
		t.Fatalf("expected at least one recorded frame event from contained session, got %+v", events)
	}
	if !hasExit {
		t.Fatalf("expected recorded exit event after contained session termination, got %+v", events)
	}
}
