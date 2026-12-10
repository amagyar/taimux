package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestMCPCapturePaginationAndValidation(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-mcp-cap-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	cfg := config.Default()
	cfg.Tmux.Socket = socket
	srv := NewServer(cfg, client)

	callRaw := func(tool string, args map[string]any) CallToolResult {
		t.Helper()
		rawArgs, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		params, err := json.Marshal(map[string]any{"name": tool, "arguments": json.RawMessage(rawArgs)})
		if err != nil {
			t.Fatal(err)
		}
		resp := srv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params})
		if resp.Error != nil {
			t.Fatalf("%s RPC error: %+v", tool, resp.Error)
		}
		return resp.Result.(CallToolResult)
	}

	if res := callRaw("taimux_start", map[string]any{"name": "cap", "cols": 80, "rows": 12, "command": "/bin/sh"}); res.IsError {
		t.Fatalf("start failed: %+v", res)
	}
	if res := callRaw("taimux_exec", map[string]any{"name": "cap", "command": "for i in $(seq 1 30); do echo MCP_LINE_$i; done"}); res.IsError {
		t.Fatalf("exec failed: %+v", res)
	}

	// 1. Oversized scale (>4) fails BEFORE injection on taimux_send, leaving server responsive.
	badSend := callRaw("taimux_send", map[string]any{
		"name":       "cap",
		"text":       "echo SHOULD_NOT_RUN",
		"enter":      true,
		"screenshot": true,
		"scale":      5.0,
	})
	if !badSend.IsError {
		t.Fatal("expected scale=5.0 on taimux_send to be rejected")
	}

	// 2. Scrollback > 50000 rejected.
	badScroll := callRaw("taimux_capture", map[string]any{"name": "cap", "scrollback": 50001})
	if !badScroll.IsError {
		t.Fatal("expected scrollback=50001 to be rejected")
	}

	// 3. MCP-first capture with small max_bytes, then continue via shared app.Service (same as CLI --cursor).
	firstRes := callRaw("taimux_capture", map[string]any{"name": "cap", "scrollback": 30, "max_bytes": 150})
	if firstRes.IsError {
		t.Fatalf("first capture failed: %+v", firstRes)
	}
	var first tmux.CaptureResult
	if err := json.Unmarshal([]byte(firstRes.Content[0].Text), &first); err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || first.NextCursor == "" {
		t.Fatalf("expected truncated MCP capture with next_cursor, got %+v", first)
	}
	if strings.Contains(first.Text, "SHOULD_NOT_RUN") {
		t.Fatal("invalid screenshot options did not prevent taimux_send injection")
	}

	// Ambiguous cursor + scrollback rejected in MCP.
	badCont := callRaw("taimux_capture", map[string]any{"name": "cap", "cursor": first.NextCursor, "scrollback": 5})
	if !badCont.IsError {
		t.Fatal("expected cursor + scrollback to be rejected in MCP")
	}

	// Continue from CLI-side service (cross-interface MCP-first -> CLI-next).
	second, err := srv.Service.Capture(ctx, tmux.CaptureOptions{Session: "cap", Cursor: first.NextCursor, MaxBytes: 150})
	if err != nil {
		t.Fatalf("CLI-side continuation of MCP cursor failed: %v", err)
	}
	if second.SnapshotID != first.SnapshotID {
		t.Fatalf("snapshot mismatch across MCP->CLI: %q != %q", second.SnapshotID, first.SnapshotID)
	}

	// Continue back in MCP (CLI-next -> MCP-next).
	if second.NextCursor != "" {
		thirdRes := callRaw("taimux_capture", map[string]any{"name": "cap", "cursor": second.NextCursor, "max_bytes": 150})
		if thirdRes.IsError {
			t.Fatalf("MCP continuation of CLI cursor failed: %+v", thirdRes)
		}
	}
}
