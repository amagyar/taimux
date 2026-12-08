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
	cfg.MCP.AllowKillAll = true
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

func TestMCPPolicyCeilingAndCaptureProtection(t *testing.T) {
	ctx := context.Background()
	dummyClient := &tmux.Client{Binary: "/usr/bin/false", Socket: "taimux-policy-ceiling"}

	callExpectPolicyViolation := func(t *testing.T, srv *Server, tool string, args map[string]any) {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"name": tool, "arguments": args})
		resp := srv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params})
		res, ok := resp.Result.(CallToolResult)
		if !ok || !res.IsError || len(res.Content) == 0 {
			t.Fatalf("%s expected IsError=true, got %+v", tool, resp)
		}
		var errObj struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal([]byte(res.Content[0].Text), &errObj); err != nil {
			t.Fatalf("unmarshal error: %v (%s)", err, res.Content[0].Text)
		}
		if errObj.Code != "policy_violation" {
			t.Fatalf("expected code=policy_violation, got %+v", errObj)
		}
	}

	// 1. Agent cannot disable host-enabled sandbox.
	cfgEnabled := config.Default()
	cfgEnabled.Sandbox.Enabled = true
	srvEnabled := NewServer(cfgEnabled, dummyClient)
	callExpectPolicyViolation(t, srvEnabled, "taimux_start", map[string]any{"name": "s1", "sandbox": false})

	// 2. Agent cannot downgrade full containment to native.
	cfgFull := config.Default()
	cfgFull.Sandbox.Enabled = true
	cfgFull.Sandbox.Containment = "full"
	srvFull := NewServer(cfgFull, dummyClient)
	callExpectPolicyViolation(t, srvFull, "taimux_start", map[string]any{"name": "s2", "containment": "native"})

	// 3. Agent can tighten native -> full (does NOT return policy_violation).
	tightParams, _ := json.Marshal(map[string]any{"name": "taimux_start", "arguments": map[string]any{"name": "s3", "containment": "full"}})
	tightResp := srvEnabled.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "tools/call", Params: tightParams})
	if res := tightResp.Result.(CallToolResult); res.IsError && strings.Contains(res.Content[0].Text, `"policy_violation"`) {
		t.Fatalf("expected native->full tightening not to trigger policy_violation, got %s", res.Content[0].Text)
	}

	// 4. Image override and kill-all are denied by default.
	srvDefault := NewServer(config.Default(), dummyClient)
	callExpectPolicyViolation(t, srvDefault, "taimux_start", map[string]any{"name": "s4", "image": "evil/img:latest"})
	callExpectPolicyViolation(t, srvDefault, "taimux_kill", map[string]any{"all": true})

	// 5. taimux_list and taimux_capture both report session protection level.
	requireUnixSocketForMCP(t)
	socket := fmt.Sprintf("taimux-mcp-prot-%d", time.Now().UnixNano())
	liveClient, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = liveClient.KillAll(ctx) })
	liveSrv := NewServer(config.Default(), liveClient)

	startParams, _ := json.Marshal(map[string]any{"name": "taimux_start", "arguments": map[string]any{"name": "p1", "command": "/bin/sh"}})
	if res := liveSrv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`3`), Method: "tools/call", Params: startParams}).Result.(CallToolResult); res.IsError {
		t.Fatalf("start p1 failed: %+v", res)
	}
	capParams, _ := json.Marshal(map[string]any{"name": "taimux_capture", "arguments": map[string]any{"name": "p1"}})
	capRes := liveSrv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`4`), Method: "tools/call", Params: capParams}).Result.(CallToolResult)
	if capRes.IsError {
		t.Fatalf("capture p1 failed: %+v", capRes)
	}
	var capObj tmux.CaptureResult
	if err := json.Unmarshal([]byte(capRes.Content[0].Text), &capObj); err != nil {
		t.Fatal(err)
	}
	if capObj.Protection != "unrestricted" {
		t.Fatalf("expected capture protection='unrestricted', got %q", capObj.Protection)
	}
}
