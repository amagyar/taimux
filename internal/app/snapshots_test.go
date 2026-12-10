package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestRetainedSnapshotBoundAndGraphemeSafePaging(t *testing.T) {
	// 1. Retained-text bound keeps newest complete rows and shifts viewport_start_row & styles.
	var lines []string
	for i := range 20 {
		lines = append(lines, fmt.Sprintf("ROW-%02d-content", i))
	}
	fullText := strings.Join(lines, "\n")
	res := &tmux.CaptureResult{
		Session:          "dev",
		Cols:             80,
		Rows:             5,
		Text:             fullText,
		ViewportStartRow: 15,
		Styles: []render.StyleSpan{
			{Row: 2, StartCol: 0, EndCol: 5, Text: "ROW-02"},
			{Row: 18, StartCol: 0, EndCol: 5, Text: "ROW-18"},
		},
	}
	snap := retainSnapshotText(res, 100)
	if snap.OmittedRows == 0 || snap.OmittedBytes == 0 {
		t.Fatalf("expected omitted rows/bytes when exceeding retention cap, got %+v", snap)
	}
	if !strings.HasSuffix(snap.Text, "ROW-19-content") {
		t.Fatalf("expected newest rows to be retained, got %q", snap.Text)
	}
	if len(snap.Text) > 100 {
		t.Fatalf("retained text length %d exceeds cap 100", len(snap.Text))
	}
	if len(snap.Styles) != 1 || snap.Styles[0].Row != 18-snap.OmittedRows {
		t.Fatalf("expected style span shifted by omitted rows (%d), got %+v", snap.OmittedRows, snap.Styles)
	}
	if snap.ViewportStartRow != 15-snap.OmittedRows {
		t.Fatalf("viewport_start_row = %d, want %d", snap.ViewportStartRow, 15-snap.OmittedRows)
	}

	// 2. Grapheme-safe paging never splits UTF-8 or multi-rune graphemes and reconstructs exactly.
	unicodeText := "A界Be\u0301👨\u200d👩\u200d👧\u200d👦Z\nsecond line"
	uSnap := cachedSnapshot{Text: unicodeText}
	// Budget smaller than the 25-byte ZWJ emoji must return budget_too_small.
	if _, _, _, _, _, err := sliceSnapshotPage(uSnap, len("A界Be\u0301"), 10); err == nil {
		t.Fatal("expected budget_too_small for grapheme larger than page budget")
	} else {
		var appErr *Error
		if !errors.As(err, &appErr) || appErr.Code != "budget_too_small" {
			t.Fatalf("expected budget_too_small error, got %v", err)
		}
	}

	// Reconstruct full text across 26-byte pages (enough for the 25-byte ZWJ family emoji).
	var rebuilt strings.Builder
	offset := 0
	for offset < len(unicodeText) {
		page, nextOff, _, _, _, err := sliceSnapshotPage(uSnap, offset, 26)
		if err != nil {
			t.Fatalf("sliceSnapshotPage at %d failed: %v", offset, err)
		}
		if nextOff <= offset {
			t.Fatalf("pagination made no progress at %d", offset)
		}
		rebuilt.WriteString(page)
		offset = nextOff
	}
	if rebuilt.String() != unicodeText {
		t.Fatalf("reconstructed text mismatch:\ngot:  %q\nwant: %q", rebuilt.String(), unicodeText)
	}
}

func TestLiveUnicodeTmuxAlignmentAndHistoryIndependentScreenshots(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-cap-uni-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	svc := NewWithConfig(client, config.Default())
	if _, err := svc.Start(ctx, tmux.StartOptions{
		Name:    "uni",
		Cols:    80,
		Rows:    12,
		Command: []string{"/bin/sh"},
	}); err != nil {
		t.Fatal(err)
	}

	// Print wide CJK text without a trailing newline to check tmux's live cursor column.
	if _, err := svc.Exec(ctx, tmux.ExecOptions{
		Session: "uni",
		Command: "for i in $(seq 1 30); do echo HIST_LINE_$i; done; echo CURRENT_MARKER_ROW",
		Timeout: 5 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}

	// Compare screenshots with scrollback=0 vs scrollback=25: must be byte-for-byte identical.
	capNoHist, err := svc.Capture(ctx, tmux.CaptureOptions{
		Session:     "uni",
		IncludeANSI: true,
		Scrollback:  0,
	})
	if err != nil {
		t.Fatal(err)
	}
	capWithHist, err := svc.Capture(ctx, tmux.CaptureOptions{
		Session:     "uni",
		IncludeANSI: true,
		Scrollback:  25,
	})
	if err != nil {
		t.Fatal(err)
	}
	if capWithHist.ViewportStartRow == 0 {
		t.Fatalf("expected non-zero viewport_start_row with scrollback, got 0")
	}
	if !strings.Contains(capWithHist.Text, "HIST_LINE_1") {
		t.Fatalf("expected scrollback text to include history, got: %q", capWithHist.Text)
	}
	pngNoHist, err := render.RenderPNG(render.RasterOptions{
		ANSI: capNoHist.ANSI, Cols: capNoHist.Cols, Rows: capNoHist.Rows,
		CursorX: capNoHist.CursorX, CursorY: capNoHist.CursorY, CursorVisible: capNoHist.CursorVisible,
		ShowCursor: true, FontSize: 14,
	})
	if err != nil {
		t.Fatal(err)
	}
	pngWithHist, err := render.RenderPNG(render.RasterOptions{
		ANSI: capWithHist.ANSI, Cols: capWithHist.Cols, Rows: capWithHist.Rows,
		CursorX: capWithHist.CursorX, CursorY: capWithHist.CursorY, CursorVisible: capWithHist.CursorVisible,
		ShowCursor: true, FontSize: 14,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pngNoHist, pngWithHist) {
		t.Fatal("viewport screenshot changed when textual scrollback was requested")
	}

	// Verify live tmux cursor column after wide Unicode matches ParseANSI cell columns.
	if _, err := svc.Exec(ctx, tmux.ExecOptions{
		Session: "uni",
		Command: "clear; printf 'A界B'",
		Timeout: 5 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	// Run printf directly in pane so cursor rests immediately after "A界B".
	cmd := "clear; printf 'A界B'"
	if _, err := svc.Send(ctx, tmux.SendOptions{Session: "uni", Text: &cmd, Enter: true, Settle: 100 * time.Millisecond, Timeout: 3 * time.Second}); err != nil {
		t.Fatal(err)
	}
	uniCap, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "uni", IncludeANSI: true})
	if err != nil {
		t.Fatal(err)
	}
	grid := render.ParseANSI(uniCap.ANSI, uniCap.Cols, uniCap.Rows, render.DraculaTheme())
	// Find the row containing "A界B" and verify 'B' is at column 3 (A=0, 界=1..2, B=3).
	foundRow := false
	for r := 0; r < grid.Rows; r++ {
		if grid.Cells[r][0].Text() == "A" && grid.Cells[r][1].Text() == "界" && grid.Cells[r][2].Continuation && grid.Cells[r][3].Text() == "B" {
			foundRow = true
			break
		}
	}
	if !foundRow {
		t.Fatalf("ParseANSI did not align live tmux A界B at cols 0,1..2,3 (text=%q)", uniCap.Text)
	}
}

func TestSnapshotCachePaginationStabilityExpiryAndConcurrency(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-cap-page-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	svc := NewWithConfig(client, config.Default())
	if _, err := svc.Start(ctx, tmux.StartOptions{Name: "p1", Cols: 80, Rows: 10, Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(ctx, tmux.StartOptions{Name: "p2", Cols: 80, Rows: 10, Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Exec(ctx, tmux.ExecOptions{
		Session: "p1",
		Command: "for i in $(seq 1 40); do printf 'PAGE_ROW_%02d_XXXXXXXXXX\\n' $i; done",
		Timeout: 5 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}

	// Capture with scrollback and small max_bytes so pagination kicks in.
	first, err := svc.Capture(ctx, tmux.CaptureOptions{
		Session:    "p1",
		Scrollback: 40,
		MaxBytes:   200,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || first.NextCursor == "" || first.SnapshotID == "" {
		t.Fatalf("expected truncated first page with cursor, got %+v", first)
	}

	// Mutate live pane p1 while paginating: continuation must read the ORIGINAL snapshot!
	if _, err := svc.Exec(ctx, tmux.ExecOptions{
		Session: "p1",
		Command: "clear; echo LIVE_MUTATION_AFTER_SNAPSHOT",
		Timeout: 5 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}

	// Session mismatch must fail explicitly.
	if _, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "p2", Cursor: first.NextCursor, MaxBytes: 200}); err == nil {
		t.Fatal("expected cursor for p1 to be rejected on p2")
	}

	// Malformed cursor must fail explicitly.
	if _, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "p1", Cursor: "not-a-valid-cursor", MaxBytes: 200}); err == nil {
		t.Fatal("expected malformed cursor to be rejected")
	}

	// Continuation combined with new selector must fail explicitly.
	if _, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "p1", Cursor: first.NextCursor, Scrollback: 10}); err == nil {
		t.Fatal("expected cursor + scrollback to be rejected")
	}

	// Drain remaining pages concurrently and sequentially; verify zero live-mutation leakage.
	var full strings.Builder
	full.WriteString(first.Text)
	cur := first.NextCursor
	for cur != "" {
		next, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "p1", Cursor: cur, MaxBytes: 200})
		if err != nil {
			t.Fatalf("continuation failed: %v", err)
		}
		if next.SnapshotID != first.SnapshotID {
			t.Fatalf("snapshot_id changed across pages: %q != %q", next.SnapshotID, first.SnapshotID)
		}
		full.WriteString(next.Text)
		cur = next.NextCursor
	}
	if strings.Contains(full.String(), "LIVE_MUTATION_AFTER_SNAPSHOT") {
		t.Fatal("continuation leaked live terminal updates after snapshot creation")
	}
	if !strings.Contains(full.String(), "PAGE_ROW_01") || !strings.Contains(full.String(), "PAGE_ROW_40") {
		t.Fatalf("paginated snapshot missing expected rows")
	}

	// Concurrent readers on the same cursor must be race-free.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, _ = svc.Capture(ctx, tmux.CaptureOptions{Session: "p1", Cursor: first.NextCursor, MaxBytes: 200})
		})
	}
	wg.Wait()

	// Expiry test with tiny TTL.
	svc.SnapshotTTL = 1 * time.Nanosecond
	time.Sleep(2 * time.Millisecond)
	if _, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "p1", Cursor: first.NextCursor, MaxBytes: 200}); err == nil {
		t.Fatal("expected expired cursor to fail explicitly")
	}
}

func TestSnapshotCacheLRUEviction(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-cap-lru-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	svc := NewWithConfig(client, config.Default())
	if _, err := svc.Start(ctx, tmux.StartOptions{Name: "lru", Cols: 80, Rows: 10, Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Exec(ctx, tmux.ExecOptions{
		Session: "lru",
		Command: "for i in $(seq 1 30); do printf 'LRU_LINE_%02d_XXXXXXXXXX\\n' $i; done",
		Timeout: 5 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}

	// Store first snapshot, measure its exact on-disk size, then cap budget to fit only 1 snapshot.
	first, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "lru", Scrollback: 30, MaxBytes: 120})
	if err != nil || first.NextCursor == "" {
		t.Fatalf("first capture failed: %+v, %v", first, err)
	}
	cacheDir, err := snapshotCacheDir(socket)
	if err != nil {
		t.Fatal(err)
	}
	idx := loadSnapshotIndexUnlocked(cacheDir)
	firstSize := idx.Entries[first.SnapshotID].SizeBytes
	if firstSize <= 0 {
		t.Fatalf("expected positive cached snapshot size, got %d", firstSize)
	}
	time.Sleep(5 * time.Millisecond)
	svc.SnapshotCacheBudget = firstSize + 64
	second, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "lru", Scrollback: 30, MaxBytes: 120})
	if err != nil || second.NextCursor == "" {
		t.Fatalf("second capture failed: %+v, %v", second, err)
	}

	if _, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "lru", Cursor: first.NextCursor, MaxBytes: 120}); err == nil {
		t.Fatal("expected evicted oldest snapshot cursor to fail explicitly")
	}
	if _, err := svc.Capture(ctx, tmux.CaptureOptions{Session: "lru", Cursor: second.NextCursor, MaxBytes: 120}); err != nil {
		t.Fatalf("expected newest snapshot cursor to survive LRU eviction, got %v", err)
	}
}
