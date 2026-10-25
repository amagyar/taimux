package recorder

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/tmux"
)

func TestRecorderInitEventsAndDifferentialFrames(t *testing.T) {
	tmp := t.TempDir()
	recDir := ResolveSessionDir(tmp, "", "dev")

	rec, err := InitSession(recDir, "dev", 120, 36)
	if err != nil {
		t.Fatalf("InitSession failed: %v", err)
	}

	shotCfg := config.Default().Screenshot

	// 1. Record initial start event
	snap1 := &tmux.CaptureResult{
		Session:       "dev",
		Cols:          120,
		Rows:          36,
		CursorX:       0,
		CursorY:       0,
		CursorVisible: true,
		Text:          "$ ",
		ANSI:          "$ ",
	}
	ev1, err := rec.RecordSnapshot("start", "start dev (120x36)", nil, 0, snap1, shotCfg)
	if err != nil {
		t.Fatalf("RecordSnapshot start failed: %v", err)
	}
	if ev1 == nil || ev1.Seq != 1 || ev1.Frame != "frames/000001.png" {
		t.Fatalf("unexpected ev1: %+v", ev1)
	}

	// Verify frame PNG exists and is valid
	pngData, err := os.ReadFile(ev1.FramePath)
	if err != nil {
		t.Fatalf("failed to read frame PNG %s: %v", ev1.FramePath, err)
	}
	if _, err := png.Decode(bytes.NewReader(pngData)); err != nil {
		t.Fatalf("invalid frame PNG: %v", err)
	}

	// 2. Calling RecordSnapshot with type="frame" and identical viewport digest skips writing a duplicate frame
	evDup, err := rec.RecordSnapshot("frame", "screen update", nil, 0, snap1, shotCfg)
	if err != nil {
		t.Fatalf("RecordSnapshot duplicate frame failed: %v", err)
	}
	if evDup != nil {
		t.Fatalf("expected nil event for unchanged frame, got: %+v", evDup)
	}

	// 3. Wait 40ms, then record changed frame and exec event via reopened session
	time.Sleep(40 * time.Millisecond)
	reopened, err := OpenSession(recDir)
	if err != nil {
		t.Fatalf("OpenSession failed: %v", err)
	}

	snap2 := &tmux.CaptureResult{
		Session:       "dev",
		Cols:          120,
		Rows:          36,
		CursorX:       2,
		CursorY:       1,
		CursorVisible: true,
		Text:          "$ go test ./...\nok  all passed\n$ ",
		ANSI:          "$ go test ./...\nok  all passed\n$ ",
	}
	ev2, err := reopened.RecordSnapshot("frame", "screen update", nil, 0, snap2, shotCfg)
	if err != nil {
		t.Fatalf("RecordSnapshot changed frame failed: %v", err)
	}
	if ev2 == nil || ev2.Seq != 2 || ev2.Frame != "frames/000002.png" || ev2.ElapsedMs <= ev1.ElapsedMs {
		t.Fatalf("unexpected ev2: %+v (ev1.ElapsedMs=%d)", ev2, ev1.ElapsedMs)
	}

	exitZero := 0
	ev3, err := reopened.RecordSnapshot("exec", "go test ./...", &exitZero, 38, snap2, shotCfg)
	if err != nil {
		t.Fatalf("RecordSnapshot exec failed: %v", err)
	}
	if ev3 == nil || ev3.Seq != 3 || ev3.Frame != "frames/000002.png" || ev3.ExitCode == nil || *ev3.ExitCode != 0 {
		t.Fatalf("expected ev3 to reuse unchanged frame 000002.png, got: %+v", ev3)
	}

	// Verify only 2 PNG files exist in frames/
	entries, err := os.ReadDir(filepath.Join(recDir, "frames"))
	if err != nil {
		t.Fatalf("ReadDir frames failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 unique PNG frames on disk, got %d", len(entries))
	}

	// Verify ReadEvents returns all 3 events with monotonic elapsed_ms
	events, err := reopened.ReadEvents()
	if err != nil {
		t.Fatalf("ReadEvents failed: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 events in events.jsonl, got %d", len(events))
	}
	if events[0].ElapsedMs > events[1].ElapsedMs || events[1].ElapsedMs > events[2].ElapsedMs {
		t.Fatalf("expected monotonic elapsed_ms timestamps, got %d, %d, %d",
			events[0].ElapsedMs, events[1].ElapsedMs, events[2].ElapsedMs)
	}
}

func TestRunSamplerDifferentialAndTimingAccuracy(t *testing.T) {
	tmp := t.TempDir()
	recDir := ResolveSessionDir(tmp, "", "sampler-test")
	rec, err := InitSession(recDir, "sampler-test", 80, 24)
	if err != nil {
		t.Fatalf("InitSession failed: %v", err)
	}

	// Simulate 8 sampler ticks at 40ms intervals:
	// Tick 0: "step 1" (new frame)
	// Tick 1, 2, 3: "step 1" (idle - 3 duplicate ticks must be skipped)
	// Tick 4: "step 2" (new frame after ~160ms)
	// Tick 5, 6: "step 2" (idle - 2 duplicate ticks must be skipped)
	// Tick 7: "step 3" (new frame after ~280ms)
	// Tick 8: ErrSessionEnded
	tickStates := []string{
		"step 1",
		"step 1",
		"step 1",
		"step 1",
		"step 2",
		"step 2",
		"step 2",
		"step 3",
	}
	idx := 0

	err = RunSampler(context.Background(), SamplerOptions{
		Recorder:   rec,
		Session:    "sampler-test",
		Interval:   40 * time.Millisecond,
		Screenshot: config.Default().Screenshot,
		SnapshotFunc: func(_ context.Context) (*tmux.CaptureResult, error) {
			if idx >= len(tickStates) {
				return nil, ErrSessionEnded
			}
			text := tickStates[idx]
			idx++
			return &tmux.CaptureResult{
				Session:       "sampler-test",
				Cols:          80,
				Rows:          24,
				CursorX:       len(text),
				CursorY:       0,
				CursorVisible: true,
				Text:          text,
				ANSI:          text,
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("RunSampler failed: %v", err)
	}

	events, err := rec.ReadEvents()
	if err != nil {
		t.Fatalf("ReadEvents failed: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("expected exactly 3 differential frame events across 8 ticks, got %d: %+v", len(events), events)
	}

	// Verify real-time elapsed_ms spacing between step 1 (tick 0) and step 2 (tick 4 >= 120ms later)
	delta12 := events[1].ElapsedMs - events[0].ElapsedMs
	if delta12 < 100 {
		t.Fatalf("expected step 2 elapsed_ms to be >= 100ms after step 1, got delta=%dms (events=%+v)", delta12, events)
	}
	delta23 := events[2].ElapsedMs - events[1].ElapsedMs
	if delta23 < 70 {
		t.Fatalf("expected step 3 elapsed_ms to be >= 70ms after step 2, got delta=%dms (events=%+v)", delta23, events)
	}

	entries, err := os.ReadDir(filepath.Join(recDir, "frames"))
	if err != nil {
		t.Fatalf("ReadDir frames failed: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 PNG files in frames/, got %d", len(entries))
	}

	// Verify GenerateHTMLReplay embeds frames and real-time elapsed_ms scheduler
	htmlPath := filepath.Join(tmp, "sampler-replay.html")
	outPath, err := GenerateHTMLReplay(rec, htmlPath)
	if err != nil {
		t.Fatalf("GenerateHTMLReplay failed: %v", err)
	}
	htmlBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile replay html failed: %v", err)
	}
	htmlStr := string(htmlBytes)
	for _, want := range []string{
		"TAIMUX FLIGHT RECORDER",
		"data:image/png;base64,",
		"next.elapsed_ms - cur.elapsed_ms",
		`data-speed="2"`,
		`data-speed="4"`,
		`id="cap-idle"`,
	} {
		if !strings.Contains(htmlStr, want) {
			t.Errorf("expected generated HTML replay to contain %q", want)
		}
	}

	// Verify recordSessionExitIfNeeded appends a session_exit event once when a session disappears without a kill event
	recordSessionExitIfNeeded(rec, config.Default().Screenshot)
	recordSessionExitIfNeeded(rec, config.Default().Screenshot)
	eventsAfterExit, err := rec.ReadEvents()
	if err != nil {
		t.Fatalf("ReadEvents after exit failed: %v", err)
	}
	if len(eventsAfterExit) != 4 || eventsAfterExit[3].Type != "session_exit" {
		t.Fatalf("expected 1 session_exit event appended (total 4), got %d: %+v", len(eventsAfterExit), eventsAfterExit)
	}
}
