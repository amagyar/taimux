package recorder

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestRecorderInitEventsAndDifferentialFrames(t *testing.T) {
	tmp := t.TempDir()
	recDir := ResolveOutputDir(tmp, "")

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
	reopened, err := OpenSession(rec.Dir)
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
	entries, err := os.ReadDir(filepath.Join(rec.Dir, "frames"))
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
	recDir := ResolveOutputDir(tmp, "")
	rec, err := InitSession(recDir, "sampler-test", 80, 24)
	if err != nil {
		t.Fatalf("InitSession failed: %v", err)
	}

	// Simulate 8 sampler ticks at 60ms intervals:
	// Tick 0: "step 1" (new frame)
	// Tick 1, 2, 3: "step 1" (idle - 3 duplicate ticks must be skipped)
	// Tick 4: "step 2" (new frame after ~240ms)
	// Tick 5, 6: "step 2" (idle - 2 duplicate ticks must be skipped)
	// Tick 7: "step 3" (new frame after ~420ms)
	// Tick 8: ErrSessionEnded
	const tickInterval = 60 * time.Millisecond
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
	var captureMs []int64
	lastState := ""

	err = RunSampler(context.Background(), SamplerOptions{
		Recorder:   rec,
		Session:    "sampler-test",
		Interval:   tickInterval,
		Screenshot: config.Default().Screenshot,
		SnapshotFunc: func(_ context.Context) (*tmux.CaptureResult, error) {
			if idx >= len(tickStates) {
				return nil, ErrSessionEnded
			}
			text := tickStates[idx]
			idx++
			if text != lastState {
				captureMs = append(captureMs, time.Now().UTC().UnixMilli()-rec.Meta.StartUnixMs)
				lastState = text
			}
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
	if len(captureMs) != 3 {
		t.Fatalf("expected 3 captured state transitions, got %d", len(captureMs))
	}

	// Verify real-time elapsed_ms spacing is preserved across skipped idle ticks
	// without being brittle to per-frame PNG rasterization/fsync jitter on shared CI runners.
	if !(events[0].ElapsedMs < events[1].ElapsedMs && events[1].ElapsedMs < events[2].ElapsedMs) {
		t.Fatalf("expected strictly increasing elapsed_ms across steps, got events=%+v", events)
	}
	for i, ev := range events {
		if ev.ElapsedMs < captureMs[i] {
			t.Fatalf("event %d elapsed_ms (%d) preceded its capture time (%d)", i, ev.ElapsedMs, captureMs[i])
		}
	}
	// Step 1 -> Step 2 spans 4 ticks (~240ms) and Step 2 -> Step 3 spans 3 ticks (~180ms);
	// total span across 7 ticks (~420ms) proves idle ticks were not compressed out of the timeline.
	delta12 := events[1].ElapsedMs - events[0].ElapsedMs
	if delta12 < 120 {
		t.Fatalf("expected step 2 elapsed_ms to be >= 120ms after step 1, got delta=%dms (events=%+v)", delta12, events)
	}
	delta23 := events[2].ElapsedMs - events[1].ElapsedMs
	if delta23 < 80 {
		t.Fatalf("expected step 3 elapsed_ms to be >= 80ms after step 2, got delta=%dms (events=%+v)", delta23, events)
	}
	totalDelta := events[2].ElapsedMs - events[0].ElapsedMs
	if totalDelta < 300 {
		t.Fatalf("expected total elapsed_ms span across 7 ticks to be >= 300ms, got %dms (events=%+v)", totalDelta, events)
	}

	entries, err := os.ReadDir(filepath.Join(rec.Dir, "frames"))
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

func TestConcurrentProducersAndSamplerOrderAndImmutability(t *testing.T) {
	root := t.TempDir()
	shot := config.Default().Screenshot
	rec, err := InitRun(root, InitOptions{Namespace: "ns-race", Session: "dev", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}

	const producers = 32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Run a live sampler concurrently with 32 independent Recorder instances opening the same run.
	samplerDone := make(chan error, 1)
	var tickCount int
	go func() {
		samplerRec, err := OpenSession(rec.Dir)
		if err != nil {
			samplerDone <- err
			return
		}
		samplerDone <- RunSampler(ctx, SamplerOptions{
			Recorder:   samplerRec,
			Session:    "dev",
			Interval:   15 * time.Millisecond,
			Screenshot: shot,
			SnapshotFunc: func(_ context.Context) (*tmux.CaptureResult, error) {
				tickCount++
				return &tmux.CaptureResult{
					Session: "dev", Cols: 80, Rows: 24,
					Text: fmt.Sprintf("sampler-tick-%d", tickCount),
					ANSI: fmt.Sprintf("sampler-tick-%d", tickCount),
				}, nil
			},
		})
	}()

	errCh := make(chan error, producers)
	doneCh := make(chan struct{}, producers)
	for i := range producers {
		go func(id int) {
			defer func() { doneCh <- struct{}{} }()
			// Each producer opens its own Recorder handle (simulating independent processes).
			w, err := OpenSession(rec.Dir)
			if err != nil {
				errCh <- err
				return
			}
			snap := &tmux.CaptureResult{
				Session: "dev", Cols: 80, Rows: 24,
				Text: fmt.Sprintf("producer-%02d", id),
				ANSI: fmt.Sprintf("producer-%02d", id),
			}
			if _, err := w.RecordEvent(EventOptions{
				Type:       "exec",
				Summary:    fmt.Sprintf("cmd-%02d", id),
				JobID:      fmt.Sprintf("job-%02d", id),
				Snapshot:   snap,
				Screenshot: shot,
			}); err != nil {
				errCh <- err
			}
		}(i)
	}
	for range producers {
		<-doneCh
	}
	cancel()
	if err := <-samplerDone; err != nil {
		t.Fatalf("sampler error: %v", err)
	}
	close(errCh)
	for err := range errCh {
		t.Fatalf("producer error: %v", err)
	}

	events, err := rec.ReadEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < producers {
		t.Fatalf("expected at least %d events, got %d", producers, len(events))
	}
	seenSeq := make(map[int]bool, len(events))
	var prevSeq int
	var prevElapsed int64
	for _, ev := range events {
		if ev.Seq != prevSeq+1 || seenSeq[ev.Seq] {
			t.Fatalf("non-contiguous or duplicate seq: got %d after %d", ev.Seq, prevSeq)
		}
		seenSeq[ev.Seq] = true
		prevSeq = ev.Seq
		if ev.ElapsedMs < prevElapsed {
			t.Fatalf("elapsed_ms regressed: %d < %d", ev.ElapsedMs, prevElapsed)
		}
		prevElapsed = ev.ElapsedMs
		if ev.Frame != "" {
			data, err := os.ReadFile(ev.FramePath)
			if err != nil {
				t.Fatalf("event %d references unpublished frame %s: %v", ev.Seq, ev.Frame, err)
			}
			if _, err := png.Decode(bytes.NewReader(data)); err != nil {
				t.Fatalf("event %d frame %s is not valid PNG: %v", ev.Seq, ev.Frame, err)
			}
		}
	}
}

func TestCrashRecoveryAndTailQuarantine(t *testing.T) {
	shot := config.Default().Screenshot
	snap := func(label string) *tmux.CaptureResult {
		return &tmux.CaptureResult{Session: "dev", Cols: 80, Rows: 24, Text: label, ANSI: label}
	}

	stages := []failStage{
		failAfterFramePublish,
		failDuringEventAppend,
		failAfterEventSync,
		failDuringCheckpointUpdate,
	}
	for _, stage := range stages {
		t.Run(string(stage), func(t *testing.T) {
			root := t.TempDir()
			rec, err := InitRun(root, InitOptions{Namespace: "ns", Session: "dev", Cols: 80, Rows: 24})
			if err != nil {
				t.Fatal(err)
			}
			ev1, err := rec.RecordSnapshot("start", "initial", nil, 0, snap("s1"), shot)
			if err != nil {
				t.Fatal(err)
			}
			frame1Bytes, err := os.ReadFile(ev1.FramePath)
			if err != nil {
				t.Fatal(err)
			}

			// Inject failure at the target commit stage.
			rec.injectFail = func(s failStage) error {
				if s == stage {
					return fmt.Errorf("injected crash at %s", stage)
				}
				return nil
			}
			_, err = rec.RecordSnapshot("exec", "crashed-op", nil, 0, snap("s2"), shot)
			if err == nil {
				t.Fatalf("expected injected failure at %s", stage)
			}
			rec.injectFail = nil

			// Reopen as a fresh process and commit a subsequent event.
			reopened, err := OpenSession(rec.Dir)
			if err != nil {
				t.Fatal(err)
			}
			evNext, err := reopened.RecordSnapshot("exec", "after-recovery", nil, 0, snap("s3"), shot)
			if err != nil {
				t.Fatalf("recovery commit failed after %s: %v", stage, err)
			}

			events, err := reopened.ReadEvents()
			if err != nil {
				t.Fatalf("ReadEvents after recovery failed: %v", err)
			}
			if stage == failAfterEventSync || stage == failDuringCheckpointUpdate {
				// Event 2 was already durably synced before crash, so recovery must preserve it and advance to seq 3.
				if len(events) != 3 || evNext.Seq != 3 {
					t.Fatalf("stage %s: expected 3 events (next seq 3), got %d (next seq %d)", stage, len(events), evNext.Seq)
				}
			} else {
				// Event 2 was never durably committed; seq 1 survives and next commit becomes seq 2 without overwriting frame 1.
				if len(events) != 2 || evNext.Seq != 2 {
					t.Fatalf("stage %s: expected 2 events (next seq 2), got %d (next seq %d)", stage, len(events), evNext.Seq)
				}
				if stage == failAfterFramePublish && evNext.Frame == "frames/000002.png" {
					t.Fatalf("stage %s: reused orphaned frame path %s instead of allocating a unique immutable frame", stage, evNext.Frame)
				}
				if stage == failDuringEventAppend {
					qEntries, err := os.ReadDir(filepath.Join(rec.Dir, "quarantine"))
					if err != nil || len(qEntries) != 1 {
						t.Fatalf("expected truncated tail to be quarantined, got %v, %v", qEntries, err)
					}
				}
			}

			// Committed frame 1 must never have been modified.
			afterFrame1, err := os.ReadFile(ev1.FramePath)
			if err != nil || !bytes.Equal(frame1Bytes, afterFrame1) {
				t.Fatalf("committed frame 1 was modified during recovery")
			}
		})
	}
}

func TestCorruptInteriorEventFailsExplicitly(t *testing.T) {
	root := t.TempDir()
	rec, err := InitRun(root, InitOptions{Namespace: "ns", Session: "dev", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rec.RecordSnapshot("start", "ok", nil, 0, nil, config.Default().Screenshot); err != nil {
		t.Fatal(err)
	}
	// Inject a corrupt interior line followed by a valid line.
	f, err := os.OpenFile(filepath.Join(rec.Dir, "events.jsonl"), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{corrupt json\n{\"seq\":3,\"elapsed_ms\":10,\"type\":\"exec\",\"summary\":\"later\"}\n")
	_ = f.Close()

	if _, err := rec.ReadEvents(); err == nil || !strings.Contains(err.Error(), "corrupt interior") {
		t.Fatalf("expected explicit corrupt interior diagnostic from ReadEvents, got: %v", err)
	}
	if _, err := rec.RecordSnapshot("exec", "new", nil, 0, nil, config.Default().Screenshot); err == nil || !strings.Contains(err.Error(), "corrupt interior") {
		t.Fatalf("expected explicit corrupt interior diagnostic from RecordSnapshot, got: %v", err)
	}
}

func TestSamplerUsesCheckpointWithoutRereadingLog(t *testing.T) {
	root := t.TempDir()
	shot := config.Default().Screenshot
	rec, err := InitRun(root, InitOptions{Namespace: "ns", Session: "dev", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	snap := &tmux.CaptureResult{Session: "dev", Cols: 80, Rows: 24, Text: "steady-screen", ANSI: "steady-screen"}
	for i := range 25 {
		if _, err := rec.RecordSnapshot("exec", fmt.Sprintf("step-%d", i), nil, 0, snap, shot); err != nil {
			t.Fatal(err)
		}
	}

	var scannedBytes int64
	rec.onLogScan = func(n int64) {
		scannedBytes += n
	}

	// 20 idle ticks + 2 active ticks should use checkpoint.json without rescanning events.jsonl.
	for range 20 {
		ev, err := rec.RecordSnapshot("frame", "screen update", nil, 0, snap, shot)
		if err != nil || ev != nil {
			t.Fatalf("idle tick expected (nil, nil), got (%+v, %v)", ev, err)
		}
	}
	snap2 := &tmux.CaptureResult{Session: "dev", Cols: 80, Rows: 24, Text: "changed-screen", ANSI: "changed-screen"}
	if _, err := rec.RecordSnapshot("frame", "screen update", nil, 0, snap2, shot); err != nil {
		t.Fatal(err)
	}
	if scannedBytes != 0 {
		t.Fatalf("expected 0 bytes scanned from events.jsonl on checkpoint fast path, got %d", scannedBytes)
	}
}
