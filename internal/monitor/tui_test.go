package monitor

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
	"golang.org/x/sys/unix"
)

func sampleSnapshot() BoardSnapshot {
	exit0 := 0
	return BoardSnapshot{
		MultiNamespace: true,
		Sessions: []SessionEntry{
			{
				Namespace: "project-b",
				Info:      tmux.SessionInfo{ID: "id-b", Name: "api-test", Cols: 120, Rows: 36, Watchers: 0, Protection: "protected", ExecutionMode: "full"},
				Badge:     "FULL",
				ActiveJob: &app.Job{ID: "id-b.job1", State: "running"},
			},
			{
				Namespace: "taimux",
				Info:      tmux.SessionInfo{ID: "id-a", Name: "opencode", Cols: 120, Rows: 36, Watchers: 1, RequireWatcher: true, Protection: "protected", ExecutionMode: "native"},
				Badge:     "SANDBOXED",
				Recording: true,
			},
		},
		SelectedKey:         SessionKey{Namespace: "project-b", ID: "id-b"},
		Preview:             &tmux.CaptureResult{Session: "api-test", Cols: 120, Rows: 36, ANSI: "\x1b[32mPASS\x1b[0m all tests"},
		EventsFromRecording: false,
		Events: []EventItem{
			{Timestamp: "15:00:01", Type: "exec", Summary: "go test", ExitCode: &exit0},
		},
	}
}

func TestUIStateNavigationWatchAttachZoomEventsAndKillConfirm(t *testing.T) {
	ui := NewUIState("", 110, 30)
	ui.ApplySnapshot(sampleSnapshot())

	frame := render.StripANSI(ui.Render())
	if !strings.Contains(frame, "TAIMUX TOP") || !strings.Contains(frame, "[project-b]") || !strings.Contains(frame, "[taimux]") {
		t.Fatalf("expected header and multi-namespace groups in frame:\n%s", frame)
	}
	if !strings.Contains(frame, "[FULL]") || !strings.Contains(frame, "PASS all tests") {
		t.Fatalf("expected FULL badge and preview text in frame:\n%s", frame)
	}

	now := time.Now()
	// Move down to second session ("opencode").
	act := ui.HandleInput(InputEvent{Key: KeyRune, Rune: 'j'}, now)
	if act.Kind != ActionRefresh || ui.Selected.ID != "id-a" {
		t.Fatalf("expected selection id-a after 'j', got act=%+v sel=%+v", act, ui.Selected)
	}

	// 'w' triggers read-only watch; 'a' triggers interactive attach.
	actW := ui.HandleInput(InputEvent{Key: KeyRune, Rune: 'w'}, now)
	if actW.Kind != ActionWatch || actW.Target.Name != "opencode" || actW.Target.SessionID != "id-a" {
		t.Fatalf("unexpected watch action: %+v", actW)
	}
	actA := ui.HandleInput(InputEvent{Key: KeyRune, Rune: 'a'}, now)
	if actA.Kind != ActionAttach || actA.Target.Name != "opencode" {
		t.Fatalf("unexpected attach action: %+v", actA)
	}

	// 'e' toggles events drawer; 'z' toggles zoom.
	ui.HandleInput(InputEvent{Key: KeyRune, Rune: 'e'}, now)
	if !ui.EventsOpen {
		t.Fatalf("expected EventsOpen=true after 'e'")
	}
	evFrame := render.StripANSI(ui.Render())
	if !strings.Contains(evFrame, "EVENTS [LIFECYCLE]") || !strings.Contains(evFrame, "go test") {
		t.Fatalf("expected events drawer in frame:\n%s", evFrame)
	}

	ui.HandleInput(InputEvent{Key: KeyRune, Rune: 'z'}, now)
	if !ui.Zoom {
		t.Fatalf("expected Zoom=true after 'z'")
	}
	zoomFrame := render.StripANSI(ui.Render())
	if !strings.Contains(zoomFrame, "ZOOM MODE") {
		t.Fatalf("expected ZOOM MODE bar:\n%s", zoomFrame)
	}
	ui.HandleInput(InputEvent{Key: KeyEsc}, now)
	if ui.Zoom {
		t.Fatalf("expected Esc to exit zoom")
	}

	// Ctrl+K opens confirmation modal bound to immutable SessionID; 'n' cancels; Ctrl+K + 'y' emits ActionKill.
	ui.HandleInput(InputEvent{Key: KeyCtrlK}, now)
	if ui.KillConfirm == nil || ui.KillConfirm.SessionID != "id-a" {
		t.Fatalf("expected KillConfirm bound to id-a, got %+v", ui.KillConfirm)
	}
	killFrame := render.StripANSI(ui.Render())
	if !strings.Contains(killFrame, "EMERGENCY KILL opencode [SANDBOXED]") {
		t.Fatalf("expected kill confirmation prompt:\n%s", killFrame)
	}
	actCancel := ui.HandleInput(InputEvent{Key: KeyRune, Rune: 'n'}, now)
	if actCancel.Kind != ActionNone || ui.KillConfirm != nil {
		t.Fatalf("expected 'n' to cancel kill confirm")
	}
	ui.HandleInput(InputEvent{Key: KeyCtrlK}, now)
	actKill := ui.HandleInput(InputEvent{Key: KeyRune, Rune: 'y'}, now)
	if actKill.Kind != ActionKill || actKill.Target.SessionID != "id-a" || actKill.Target.Namespace != "taimux" {
		t.Fatalf("expected ActionKill for id-a in taimux, got %+v", actKill)
	}
}

func TestUIStateMouseClickAndDoubleClickWatch(t *testing.T) {
	ui := NewUIState("", 100, 25)
	ui.ApplySnapshot(sampleSnapshot())
	_ = ui.Render() // populate lastLayout rowToSession map

	// Find the screen row mapped to session index 1 ("opencode").
	targetRow := -1
	for row, idx := range ui.lastLayout.rowToSession {
		if idx == 1 {
			targetRow = row
			break
		}
	}
	if targetRow < 0 {
		t.Fatalf("session 1 not mapped in sidebar layout: %+v", ui.lastLayout.rowToSession)
	}

	t0 := time.Now()
	// First click selects session 1.
	act1 := ui.HandleInput(InputEvent{Mouse: MousePress, MouseButton: 0, MouseCol: 4, MouseRow: targetRow}, t0)
	if act1.Kind != ActionRefresh || ui.Selected.ID != "id-a" {
		t.Fatalf("expected click to select id-a, got act=%+v sel=%+v", act1, ui.Selected)
	}
	// Second click within threshold triggers ActionWatch.
	act2 := ui.HandleInput(InputEvent{Mouse: MousePress, MouseButton: 0, MouseCol: 4, MouseRow: targetRow}, t0.Add(150*time.Millisecond))
	if act2.Kind != ActionWatch || act2.Target.SessionID != "id-a" {
		t.Fatalf("expected double-click to trigger ActionWatch for id-a, got %+v", act2)
	}

	// Wheel up over sidebar moves selection back to session 0 ("api-test").
	actWheelSide := ui.HandleInput(InputEvent{Mouse: MouseWheelUp, MouseCol: 4, MouseRow: targetRow}, t0.Add(200*time.Millisecond))
	if actWheelSide.Kind != ActionRefresh || ui.Selected.ID != "id-b" {
		t.Fatalf("expected sidebar wheel up to select id-b, got act=%+v sel=%+v", actWheelSide, ui.Selected)
	}

	// Wheel down over preview pane increases PanRow; wheel up decreases it.
	previewCol := ui.lastLayout.detailLeft + 2
	previewRow := ui.lastLayout.previewTop + 1
	ui.HandleInput(InputEvent{Mouse: MouseWheelDown, MouseCol: previewCol, MouseRow: previewRow}, t0.Add(250*time.Millisecond))
	if ui.PanRow == 0 {
		t.Fatalf("expected preview wheel down to increase PanRow")
	}
	ui.HandleInput(InputEvent{Mouse: MouseWheelUp, MouseCol: previewCol, MouseRow: previewRow}, t0.Add(300*time.Millisecond))
	if ui.PanRow != 0 {
		t.Fatalf("expected preview wheel up to return PanRow to 0, got %d", ui.PanRow)
	}

	// Wheel over open events drawer adjusts EventsScroll.
	ui.EventsOpen = true
	_ = ui.Render()
	eventsRow := ui.lastLayout.eventsTop + 1
	ui.HandleInput(InputEvent{Mouse: MouseWheelDown, MouseCol: previewCol, MouseRow: eventsRow}, t0.Add(350*time.Millisecond))
	if ui.EventsScroll == 0 {
		t.Fatalf("expected events drawer wheel down to increase EventsScroll")
	}
	ui.HandleInput(InputEvent{Mouse: MouseWheelUp, MouseCol: previewCol, MouseRow: eventsRow}, t0.Add(400*time.Millisecond))
	if ui.EventsScroll != 0 {
		t.Fatalf("expected events drawer wheel up to return EventsScroll to 0, got %d", ui.EventsScroll)
	}
}

func TestRunAttachSuspendResumeRoundTrip(t *testing.T) {
	ptm, pts, err := openTestPTY()
	if err != nil {
		t.Skipf("openTestPTY unavailable in this environment: %v", err)
	}
	defer ptm.Close()
	defer pts.Close()

	// Drain PTY master output in the background so writes never block.
	var outMu sync.Mutex
	var outBuf strings.Builder
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptm.Read(buf)
			if n > 0 {
				outMu.Lock()
				outBuf.Write(buf[:n])
				outMu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	c := NewCollector(CollectorOptions{ExplicitNamespace: "taimux"})
	c.listNamespace = func(ctx context.Context, ns string) ([]tmux.SessionInfo, error) {
		return []tmux.SessionInfo{
			{ID: "id-1", Name: "api-test", Cols: 80, Rows: 24, Protection: "protected"},
		}, nil
	}
	c.sessionJobs = func(string, string) ([]app.Job, error) { return nil, nil }
	c.activeRecordingDir = func(string, string) (string, error) { return "", nil }
	c.captureSession = func(ctx context.Context, ns, name string) (*tmux.CaptureResult, error) {
		return &tmux.CaptureResult{Session: name, Cols: 80, Rows: 24, Text: "ready"}, nil
	}

	attachedCh := make(chan struct{}, 1)
	var gotNS, gotName string
	var gotWatch, canonicalDuringAttach bool

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- Run(ctx, RunOptions{
			Stdin:             pts,
			Stdout:            pts,
			Collector:         c,
			ExplicitNamespace: "taimux",
			Interval:          200 * time.Millisecond,
			AttachFunc: func(ns, name string, watch bool) error {
				gotNS, gotName, gotWatch = ns, name, watch
				if termios, err := unix.IoctlGetTermios(int(pts.Fd()), ioctlReadTermios); err == nil {
					canonicalDuringAttach = termios.Lflag&unix.ICANON != 0
				}
				attachedCh <- struct{}{}
				return nil
			},
		})
	}()

	// Wait for initial frame, then send 'w' to trigger watch attach handoff.
	ready := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		outMu.Lock()
		ready = strings.Contains(outBuf.String(), "TAIMUX TOP")
		outMu.Unlock()
		if ready {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("timed out waiting for initial TAIMUX TOP frame")
	}
	if _, err := io.WriteString(ptm, "w"); err != nil {
		t.Fatalf("write 'w' failed: %v", err)
	}

	select {
	case <-attachedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for AttachFunc")
	}
	if gotNS != "taimux" || gotName != "api-test" || !gotWatch {
		t.Fatalf("unexpected AttachFunc args: ns=%q name=%q watch=%v", gotNS, gotName, gotWatch)
	}
	if !canonicalDuringAttach {
		t.Fatalf("expected TTY to be restored to canonical mode while AttachFunc ran")
	}

	// Wait for resume frame, then send 'q' to exit cleanly.
	resumed := false
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		outMu.Lock()
		resumed = strings.Contains(outBuf.String(), "Returned from api-test")
		outMu.Unlock()
		if resumed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !resumed {
		t.Fatalf("timed out waiting for resume frame 'Returned from api-test'")
	}
	if _, err := io.WriteString(ptm, "q"); err != nil {
		t.Fatalf("write 'q' failed: %v", err)
	}

	select {
	case err := <-runErrCh:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Run to exit after 'q'")
	}

	// Verify terminal is restored to canonical mode after Run exits.
	if termios, err := unix.IoctlGetTermios(int(pts.Fd()), ioctlReadTermios); err != nil || termios.Lflag&unix.ICANON == 0 {
		t.Fatalf("expected TTY restored to canonical mode after exit, err=%v", err)
	}
}

func TestUIStateEmptyAndSmallTerminalRender(t *testing.T) {
	ui := NewUIState("", 60, 14)
	frame := render.StripANSI(ui.Render())
	if !strings.Contains(frame, "No active taimux sessions found") {
		t.Fatalf("expected empty state message, got:\n%s", frame)
	}
}

func TestUIStateStatusBannerAutoClears(t *testing.T) {
	ui := NewUIState("", 100, 24)
	ui.ApplySnapshot(sampleSnapshot())
	t0 := time.Now()

	ui.SetStatus("Terminated stuck (UNRESTRICTED)", false, t0)
	if !strings.Contains(render.StripANSI(ui.Render()), "Terminated stuck") {
		t.Fatalf("expected status banner to render immediately")
	}
	// Still visible before TTL elapses.
	if ui.ClearExpiredStatus(t0.Add(2 * time.Second)) {
		t.Fatalf("status banner cleared too early")
	}
	// Clears once TTL elapses and restores shortcut bar.
	if !ui.ClearExpiredStatus(t0.Add(statusInfoTTL)) {
		t.Fatalf("expected status banner to clear after TTL")
	}
	if !strings.Contains(render.StripANSI(ui.Render()), "[j/k] Select") {
		t.Fatalf("expected shortcuts bar restored after banner expiry")
	}

	// Also clears immediately on next user keypress.
	ui.SetStatus("Refreshed", false, t0)
	ui.HandleInput(InputEvent{Key: KeyRune, Rune: 'j'}, t0.Add(100*time.Millisecond))
	if ui.StatusMsg != "" {
		t.Fatalf("expected status banner cleared on next keypress, got %q", ui.StatusMsg)
	}
}

func TestUIStateApplySnapshotPreservesUserSelectionAgainstStalePoll(t *testing.T) {
	ui := NewUIState("", 100, 25)
	snap := sampleSnapshot()
	ui.ApplySnapshot(snap)

	// User switches selection to session 1 ("opencode", id-a).
	ui.Selected = SessionKey{Namespace: "taimux", ID: "id-a"}

	// A stale snapshot collected for session 0 ("api-test", id-b) arrives.
	stale := sampleSnapshot()
	stale.SelectedKey = SessionKey{Namespace: "project-b", ID: "id-b"}
	ui.ApplySnapshot(stale)

	if ui.Selected != (SessionKey{Namespace: "taimux", ID: "id-a"}) {
		t.Fatalf("expected ApplySnapshot to preserve id-a, got %+v", ui.Selected)
	}

	// If the currently selected session disappears, selection falls back to snapshot's SelectedKey.
	gone := sampleSnapshot()
	gone.Sessions = gone.Sessions[:1] // only id-b remains
	gone.SelectedKey = SessionKey{Namespace: "project-b", ID: "id-b"}
	ui.ApplySnapshot(gone)

	if ui.Selected != (SessionKey{Namespace: "project-b", ID: "id-b"}) {
		t.Fatalf("expected fallback to id-b when id-a disappears, got %+v", ui.Selected)
	}
}

func TestRunMouseClickDuringInFlightPollDoesNotRevertSelection(t *testing.T) {
	ptm, pts, err := openTestPTY()
	if err != nil {
		t.Skipf("openTestPTY unavailable in this environment: %v", err)
	}
	defer ptm.Close()
	defer pts.Close()

	var outMu sync.Mutex
	var outBuf strings.Builder
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptm.Read(buf)
			if n > 0 {
				outMu.Lock()
				outBuf.Write(buf[:n])
				outMu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	var mu sync.Mutex
	blockSecondTest2Poll := false
	test2PollStarted := make(chan struct{}, 1)
	releaseTest2Poll := make(chan struct{})
	test1CapturedAfterClick := make(chan struct{}, 1)
	afterClick := false

	c := NewCollector(CollectorOptions{ExplicitNamespace: "taimux"})
	c.listNamespace = func(ctx context.Context, ns string) ([]tmux.SessionInfo, error) {
		return []tmux.SessionInfo{
			{ID: "id-1", Name: "test", Cols: 80, Rows: 24, Protection: "protected"},
			{ID: "id-2", Name: "test2", Cols: 80, Rows: 24, Protection: "protected"},
		}, nil
	}
	c.sessionJobs = func(string, string) ([]app.Job, error) { return nil, nil }
	c.activeRecordingDir = func(string, string) (string, error) { return "", nil }
	c.captureSession = func(ctx context.Context, ns, name string) (*tmux.CaptureResult, error) {
		mu.Lock()
		shouldBlock := blockSecondTest2Poll && name == "test2"
		if shouldBlock {
			blockSecondTest2Poll = false
		}
		isAfterClick := afterClick
		mu.Unlock()

		if shouldBlock {
			select {
			case test2PollStarted <- struct{}{}:
			default:
			}
			// Simulate a slow in-flight poll that ignores ctx cancellation and
			// finishes only after the user has already clicked "test".
			<-releaseTest2Poll
		}
		if isAfterClick && name == "test" {
			select {
			case test1CapturedAfterClick <- struct{}{}:
			default:
			}
		}
		return &tmux.CaptureResult{Session: name, Cols: 80, Rows: 24, Text: "PREVIEW_" + name}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- Run(ctx, RunOptions{
			Stdin:             pts,
			Stdout:            pts,
			Collector:         c,
			ExplicitNamespace: "taimux",
			Interval:          80 * time.Millisecond,
		})
	}()

	waitForText := func(needle string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			outMu.Lock()
			ok := strings.Contains(outBuf.String(), needle)
			outMu.Unlock()
			if ok {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q in TUI output", needle)
	}

	// Wait for initial render with "test" selected.
	waitForText("PREVIEW_test")

	// Click on "test2" (sidebar row 3 -> 1-based row 4, col 3).
	if _, err := io.WriteString(ptm, "\x1b[<0;3;4M\x1b[<0;3;4m"); err != nil {
		t.Fatalf("write click test2 failed: %v", err)
	}
	waitForText("PREVIEW_test2")

	// Arm blocking for the next periodic poll of "test2".
	mu.Lock()
	blockSecondTest2Poll = true
	mu.Unlock()

	select {
	case <-test2PollStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight test2 poll to start")
	}

	// While the "test2" poll is in flight, click on "test" (sidebar row 2 -> 1-based row 3, col 3).
	mu.Lock()
	afterClick = true
	mu.Unlock()
	if _, err := io.WriteString(ptm, "\x1b[<0;3;3M\x1b[<0;3;3m"); err != nil {
		t.Fatalf("write click test failed: %v", err)
	}

	// Give the event loop a moment to process the click before releasing the stale poll.
	time.Sleep(40 * time.Millisecond)
	close(releaseTest2Poll)

	// Verify a fresh poll for "test" runs and completes after the stale "test2" poll finishes.
	select {
	case <-test1CapturedAfterClick:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fresh capture of 'test' after clicking during in-flight poll")
	}

	// Let one more tick settle and verify the latest rendered frame still has "> test" selected, not "> test2".
	time.Sleep(120 * time.Millisecond)
	outMu.Lock()
	fullOut := render.StripANSI(outBuf.String())
	outMu.Unlock()
	lastTestIdx := strings.LastIndex(fullOut, "> test ")
	lastTest2Idx := strings.LastIndex(fullOut, "> test2 ")
	if lastTestIdx < 0 || lastTestIdx < lastTest2Idx {
		t.Fatalf("expected final selection to stay on 'test' (lastTestIdx=%d, lastTest2Idx=%d)", lastTestIdx, lastTest2Idx)
	}

	if _, err := io.WriteString(ptm, "q"); err != nil {
		t.Fatalf("write 'q' failed: %v", err)
	}
	select {
	case err := <-runErrCh:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Run to exit after 'q'")
	}
}
