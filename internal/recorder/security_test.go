package recorder_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/sandbox"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestSamplerUsesProtectedSessionEndpoint(t *testing.T) {
	c, err := tmux.NewClient("", fmt.Sprintf("taimux-protected-recorder-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { c.KillAll(ctx) })
	work := t.TempDir()
	if _, err := c.Start(ctx, tmux.StartOptions{Name: "recorded", WorkDir: work, Command: []string{"/bin/sh"}, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work}}}); err != nil {
		t.Fatal(err)
	}
	rec, err := recorder.InitSession(t.TempDir(), "recorded", 120, 36)
	if err != nil {
		t.Fatal(err)
	}
	samplerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- recorder.RunSampler(samplerCtx, recorder.SamplerOptions{Client: c, Recorder: rec, Session: "recorded", Interval: 30 * time.Millisecond, Screenshot: config.Default().Screenshot})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		events, _ := rec.ReadEvents()
		if len(events) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := app.New(c).Exec(ctx, tmux.ExecOptions{Session: "recorded", Command: "echo RECORDED_PROTECTED_SCREEN", Timeout: 3 * time.Second}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		events, _ := rec.ReadEvents()
		if len(events) > 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := c.Kill(ctx, "recorded"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sampler did not stop with protected session")
	}
	events, err := rec.ReadEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 3 || events[len(events)-1].Type != "session_exit" {
		t.Fatalf("protected recording incomplete: %+v", events)
	}
}
