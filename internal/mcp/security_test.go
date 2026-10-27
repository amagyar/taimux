package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/tmux"
)

func TestMCPMixedPolicyNamespace(t *testing.T) {
	requireUnixSocketForMCP(t)
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-mcp-mixed-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	other, err := tmux.NewClient("", socket+"-other")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(ctx); other.KillAll(ctx) })
	if _, err := other.Start(ctx, tmux.StartOptions{Name: "untouched", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Tmux.Socket = socket
	cfg.Sandbox.AllowNetwork = false
	cfg.Sandbox.WritablePaths = []string{"."}
	srv := NewServer(cfg, c)
	call := func(tool string, args map[string]any) string {
		t.Helper()
		params, err := json.Marshal(map[string]any{"name": tool, "arguments": args})
		if err != nil {
			t.Fatal(err)
		}
		resp := srv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params})
		if resp.Error != nil {
			t.Fatalf("%s: %+v", tool, resp.Error)
		}
		result, ok := resp.Result.(CallToolResult)
		if !ok || result.IsError || len(result.Content) == 0 {
			t.Fatalf("%s: %+v", tool, resp.Result)
		}
		return result.Content[0].Text
	}
	work := t.TempDir()
	for _, name := range []string{"open", "protected-a", "protected-b"} {
		dir := filepath.Join(work, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		srv.Config.Sandbox.Enabled = name != "open"
		out := call("taimux_start", map[string]any{"name": name, "workdir": dir, "command": "exec /bin/sh"})
		var info tmux.SessionInfo
		if err := json.Unmarshal([]byte(out), &info); err != nil {
			t.Fatal(err)
		}
		if (info.Protection == "protected") != srv.Config.Sandbox.Enabled {
			t.Fatalf("incorrect protection: %+v", info)
		}
		call("taimux_exec", map[string]any{"name": name, "command": "echo MARKER_" + name})
		out = call("taimux_capture", map[string]any{"name": name})
		if !strings.Contains(out, "MARKER_"+name) {
			t.Fatalf("capture reached wrong endpoint: %s", out)
		}
	}
	var list []tmux.SessionInfo
	if err := json.Unmarshal([]byte(call("taimux_list", map[string]any{})), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("incomplete mixed session list: %+v", list)
	}
	call("taimux_kill", map[string]any{"name": "protected-a"})
	if !c.HasSession(ctx, "open") || !c.HasSession(ctx, "protected-b") {
		t.Fatal("per-name kill affected another endpoint")
	}
	call("taimux_kill", map[string]any{"all": true})
	list, err = c.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("namespace cleanup incomplete: %+v %v", list, err)
	}
	if !other.HasSession(ctx, "untouched") {
		t.Fatal("namespace cleanup affected a different namespace")
	}
}
