package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestMCPRecordingParityWithSharedService(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-mcp-rec-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Tmux.Socket = socket
	cfg.Recording.Enabled = true
	cfg.Recording.OutputDir = root
	cfg.Recording.IntervalMs = 200
	srv := NewServer(cfg, client)
	t.Cleanup(func() { _ = srv.Service.KillAll(ctx) })

	call := func(tool string, args map[string]any) CallToolResult {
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
		res, ok := resp.Result.(CallToolResult)
		if !ok {
			t.Fatalf("%s unexpected result type %T", tool, resp.Result)
		}
		if res.IsError {
			t.Fatalf("%s tool error: %+v", tool, res.Content)
		}
		return res
	}

	startRes := call("taimux_start", map[string]any{"name": "mcp-dev", "command": "/bin/sh", "workdir": t.TempDir()})
	var info tmux.SessionInfo
	if err := json.Unmarshal([]byte(startRes.Content[0].Text), &info); err != nil {
		t.Fatal(err)
	}
	if info.RecordingRunID == "" || info.RecordingDir == "" {
		t.Fatalf("MCP taimux_start did not initialize recording: %+v", info)
	}

	call("taimux_exec", map[string]any{"name": "mcp-dev", "command": "echo MCP_RECORDED"})
	call("taimux_send", map[string]any{"name": "mcp-dev", "text": "echo MCP_SENT", "enter": true, "settle_ms": 100})
	call("taimux_capture", map[string]any{"name": "mcp-dev"})
	call("taimux_kill", map[string]any{"name": "mcp-dev"})

	rec, err := recorder.FindRun(root, info.RecordingRunID)
	if err != nil {
		t.Fatalf("FindRun failed for MCP recording: %v", err)
	}
	events, err := rec.ReadEvents()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, ev := range events {
		counts[ev.Type]++
	}
	for _, wantType := range []string{"start", "exec", "job_completed", "send", "capture", "kill"} {
		if counts[wantType] != 1 {
			t.Fatalf("MCP recording expected 1 %q event, got %d (all: %v)", wantType, counts[wantType], counts)
		}
	}
}
