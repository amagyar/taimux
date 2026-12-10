package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/sandbox"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestMCPStartContainmentValidation(t *testing.T) {
	cfg := config.Default()
	client := &tmux.Client{Binary: "/usr/bin/true", Socket: "taimux-mcp-containment-test"}
	srv := NewServer(cfg, client)

	// Full containment with sandboxing disabled (default) must fail with invalid_argument.
	res := srv.HandleRequest(context.Background(), Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_start","arguments":{"name":"bad-full","containment":"full"}}`),
	})
	callRes, ok := res.Result.(CallToolResult)
	if !ok || !callRes.IsError {
		t.Fatalf("expected error tool result for full containment without sandbox, got %#v", res)
	}
	if len(callRes.Content) == 0 || !strings.Contains(callRes.Content[0].Text, "sandbox") {
		t.Fatalf("expected sandbox error message, got %+v", callRes.Content)
	}

	// Explicit sandbox:false with containment:full must fail even if config had sandbox.enabled=true.
	cfgEnabled := config.Default()
	cfgEnabled.Sandbox.Enabled = true
	srvEnabled := NewServer(cfgEnabled, client)
	res2 := srvEnabled.HandleRequest(context.Background(), Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`2`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_start","arguments":{"name":"contradictory","containment":"full","sandbox":false}}`),
	})
	callRes2, ok := res2.Result.(CallToolResult)
	if !ok || !callRes2.IsError {
		t.Fatalf("expected error for contradictory full+sandbox:false, got %#v", res2)
	}

	// Invalid containment enum value must be rejected by validateTool.
	res3 := srv.HandleRequest(context.Background(), Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`3`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_start","arguments":{"name":"bad-mode","containment":"bogus"}}`),
	})
	callRes3, ok := res3.Result.(CallToolResult)
	if !ok || !callRes3.IsError {
		t.Fatalf("expected error for invalid containment value, got %#v", res3)
	}
}

func TestLiveMCPFullContainmentConformance(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	p, required := sandbox.ConformancePolicyFromEnv()
	adapter, _, err := sandbox.ResolveFullEngine(ctx, p, runtime.GOOS, sandbox.OSCommandRunner{}, sandbox.DefaultCapabilityMatrix)
	if err != nil {
		if required {
			t.Fatalf("required full-containment engine %q unavailable on %s: %v", p.Engine, runtime.GOOS, err)
		}
		t.Skipf("%s unavailable on %s: %v", p.Engine, runtime.GOOS, err)
	}
	p.Engine = adapter.Engine
	if _, err := sandbox.ResolveAndProbeImage(ctx, adapter, p.EffectiveImage(), nil); err != nil {
		if required {
			t.Fatalf("required conformance image %q unavailable on %s/%s: %v", p.EffectiveImage(), adapter.Engine, runtime.GOOS, err)
		}
		t.Skipf("image unavailable: %v", err)
	}

	workDir, err := os.MkdirTemp("/tmp", "tmx-mcp-full-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })

	socket := fmt.Sprintf("taimux-mcp-full-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(context.Background()) })

	cfg := config.Default()
	cfg.Tmux.Socket = socket
	cfg.Sandbox.AllowNetwork = false
	cfg.MCP.AllowImageOverride = true
	srv := NewServer(cfg, client)

	// 1. Start full-containment session via MCP taimux_start.
	startParams, _ := json.Marshal(map[string]any{
		"name": "taimux_start",
		"arguments": map[string]any{
			"name":        "mcpbox",
			"workdir":     workDir,
			"sandbox":     true,
			"containment": "full",
			"engine":      p.Engine,
			"image":       p.EffectiveImage(),
		},
	})
	startResp := srv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`10`), Method: "tools/call", Params: startParams})
	startRes, ok := startResp.Result.(CallToolResult)
	if !ok || startRes.IsError || len(startRes.Content) == 0 {
		t.Fatalf("MCP taimux_start full failed: %#v", startResp)
	}
	var started tmux.SessionInfo
	if err := json.Unmarshal([]byte(startRes.Content[0].Text), &started); err != nil {
		t.Fatalf("unmarshal MCP start result: %v\n%s", err, startRes.Content[0].Text)
	}
	if started.ExecutionMode != "full" || started.CleanupScope != tmux.CleanupScopeContainer || started.Protection != "protected" {
		t.Fatalf("MCP taimux_start missing containment fields: %+v", started)
	}

	// 2. Execute command via MCP taimux_exec.
	execResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`11`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_exec","arguments":{"name":"mcpbox","command":"echo MCP_FULL_OK"}}`),
	})
	execRes, ok := execResp.Result.(CallToolResult)
	if !ok || execRes.IsError || !strings.Contains(execRes.Content[0].Text, "MCP_FULL_OK") {
		t.Fatalf("MCP taimux_exec full failed: %#v", execResp)
	}

	// 3. Kill via MCP taimux_kill.
	killResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`12`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_kill","arguments":{"name":"mcpbox"}}`),
	})
	killRes, ok := killResp.Result.(CallToolResult)
	if !ok || killRes.IsError {
		t.Fatalf("MCP taimux_kill full failed: %#v", killResp)
	}
}
