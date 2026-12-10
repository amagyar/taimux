package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/tmux"
)

func TestCLICapturePaginationAndTextTruncationMarker(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-cli-cap-%d", time.Now().UnixNano())
	run := func(args ...string) string {
		t.Helper()
		out, stderr, err := executeCLI(append([]string{"--socket", socket}, args...)...)
		if err != nil {
			t.Fatalf("CLI %q: %v (%s)", args, err, stderr)
		}
		return out
	}
	t.Cleanup(func() { _, _, _ = executeCLI("--socket", socket, "kill", "--all") })

	run("start", "capcli", "--cols", "80", "--rows", "12", "--", "/bin/sh")
	run("exec", "capcli", "for i in $(seq 1 30); do printf 'CLI_PAGE_%02d_XXXXXXXXXX\\n' $i; done")

	// 1. Text mode emits a clearly separated [taimux: truncated ...] annotation.
	textOut := run("capture", "capcli", "--scrollback", "30", "--max-bytes", "150")
	if !strings.Contains(textOut, "[taimux: truncated snapshot=") || !strings.Contains(textOut, "next_cursor=") {
		t.Fatalf("expected text-mode truncation marker, got:\n%s", textOut)
	}

	// 2. JSON mode returns snapshot_id, has_more, and next_cursor, and --cursor continues cleanly.
	var first tmux.CaptureResult
	if err := json.Unmarshal([]byte(run("capture", "capcli", "--scrollback", "30", "--max-bytes", "150", "--format", "json")), &first); err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || first.NextCursor == "" || first.SnapshotID == "" {
		t.Fatalf("expected paginated JSON capture, got %+v", first)
	}

	// Combining --cursor with --scrollback must fail explicitly.
	if _, _, err := executeCLI("--socket", socket, "capture", "capcli", "--cursor", first.NextCursor, "--scrollback", "5"); err == nil {
		t.Fatal("expected --cursor + --scrollback to be rejected")
	}

	var second tmux.CaptureResult
	if err := json.Unmarshal([]byte(run("capture", "capcli", "--cursor", first.NextCursor, "--max-bytes", "150", "--format", "json")), &second); err != nil {
		t.Fatal(err)
	}
	if second.SnapshotID != first.SnapshotID {
		t.Fatalf("continuation snapshot_id mismatch: %q != %q", second.SnapshotID, first.SnapshotID)
	}
}
