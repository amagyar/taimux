package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestMCPToolDefinitionsAdditionalPropertiesAndCount(t *testing.T) {
	defs := ToolDefinitions()
	if len(defs) != 14 {
		t.Fatalf("expected 14 MCP tools, got %d", len(defs))
	}
	for _, d := range defs {
		ap, ok := d.InputSchema["additionalProperties"].(bool)
		if !ok || ap {
			t.Fatalf("expected additionalProperties=false on %s, got %#v", d.Name, d.InputSchema["additionalProperties"])
		}
	}
}

func TestMCPValidateToolAndArgumentErrors(t *testing.T) {
	srv := NewServer(config.Default(), &tmux.Client{Socket: "taimux-mcp-val-test"})
	ctx := context.Background()

	call := func(name string, rawArgs string) CallToolResult {
		t.Helper()
		params, err := json.Marshal(map[string]any{
			"name":      name,
			"arguments": json.RawMessage(rawArgs),
		})
		if err != nil {
			t.Fatal(err)
		}
		resp := srv.HandleRequest(ctx, Request{
			JSONRPC: "2.0",
			ID:      json.RawMessage("1"),
			Method:  "tools/call",
			Params:  params,
		})
		res, ok := resp.Result.(CallToolResult)
		if !ok {
			t.Fatalf("expected CallToolResult, got %#v", resp)
		}
		return res
	}

	assertInvalid := func(label, name, rawArgs, substr string) {
		t.Helper()
		res := call(name, rawArgs)
		if !res.IsError || len(res.Content) == 0 {
			t.Fatalf("%s: expected error result, got %+v", label, res)
		}
		var appErr app.Error
		if err := json.Unmarshal([]byte(res.Content[0].Text), &appErr); err != nil {
			t.Fatalf("%s: expected structured app.Error JSON, got %q", label, res.Content[0].Text)
		}
		if appErr.Code != "invalid_argument" {
			t.Fatalf("%s: expected code=invalid_argument, got %+v", label, appErr)
		}
		if substr != "" && !strings.Contains(appErr.Message, substr) {
			t.Fatalf("%s: expected message containing %q, got %q", label, substr, appErr.Message)
		}
	}

	assertInvalid("null-args", "taimux_start", `null`, "null")
	assertInvalid("missing-required", "taimux_start", `{}`, "name: is required")
	assertInvalid("unknown-arg", "taimux_start", `{"name":"a","bogus":1}`, "unknown argument")
	assertInvalid("null-field", "taimux_start", `{"name":"a","command":null}`, "null is not supported")
	assertInvalid("start-zero-cols", "taimux_start", `{"name":"a","cols":0}`, "cols:")
	assertInvalid("start-neg-rows", "taimux_start", `{"name":"a","rows":-5}`, "rows:")
	assertInvalid("start-huge-cols", "taimux_start", `{"name":"a","cols":1200}`, "cols:")
	assertInvalid("type-mismatch", "taimux_start", `{"name":123}`, "arguments:")
	assertInvalid("resize-missing-cols", "taimux_resize", `{"name":"a","rows":24}`, "cols: is required")
	assertInvalid("resize-bad-rows", "taimux_resize", `{"name":"a","cols":80,"rows":"bad"}`, "rows: must be an integer")
	assertInvalid("job-output-limit-zero", "taimux_job_output", `{"job_id":"x","limit":0}`, "limit:")
	assertInvalid("job-output-offset-neg", "taimux_job_output", `{"job_id":"x","offset":-1}`, "offset:")
	assertInvalid("mouse-match-and-coords", "taimux_mouse", `{"name":"a","match":"ok","col":1,"row":1}`, "cannot combine")
	assertInvalid("mouse-neither", "taimux_mouse", `{"name":"a","action":"click"}`, "provide either")
	assertInvalid("mouse-neg-match-index", "taimux_mouse", `{"name":"a","match":"ok","match_index":-1}`, "match_index:")
	assertInvalid("mouse-drag-missing-dest", "taimux_mouse", `{"name":"a","action":"drag","col":1,"row":1}`, "to_col")
	assertInvalid("capture-bad-region", "taimux_capture", `{"name":"a","region":"bad"}`, "region:")

	// Omitted arguments on tools/call with required args returns invalid_argument (not raw JSON error).
	resp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("2"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_start"}`),
	})
	res := resp.Result.(CallToolResult)
	if !res.IsError || !strings.Contains(res.Content[0].Text, `"invalid_argument"`) {
		t.Fatalf("expected invalid_argument for omitted arguments on taimux_start, got %+v", res)
	}
}

func TestMCPJSONRPCAndSanitizedJobErrors(t *testing.T) {
	srv := NewServer(config.Default(), &tmux.Client{Socket: "taimux-mcp-rpc-test"})
	ctx := context.Background()

	// Unknown method -> -32601
	resp := srv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "no/such/method"})
	if resp.Error == nil || resp.Error.Code != -32601 {
		t.Fatalf("expected -32601 for unknown method, got %+v", resp)
	}

	// Invalid tools/call params -> -32602
	resp = srv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage("2"), Method: "tools/call", Params: json.RawMessage(`"bad"`)})
	if resp.Error == nil || resp.Error.Code != -32602 {
		t.Fatalf("expected -32602 for invalid tools/call params, got %+v", resp)
	}

	// Parse error over stdio transport -> -32700
	var out bytes.Buffer
	if err := srv.Serve(ctx, strings.NewReader("{bad json\n"), &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	var rpcResp Response
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &rpcResp); err != nil {
		t.Fatalf("unmarshal parse error response: %v (%s)", err, out.String())
	}
	if rpcResp.Error == nil || rpcResp.Error.Code != -32700 {
		t.Fatalf("expected -32700 parse error, got %+v", rpcResp)
	}

	// taimux_job_status, taimux_job_cancel, and taimux_job_wait (with timeout_ms: 0) on missing job return sanitized job_not_found.
	missingID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"taimux_job_status", map[string]any{"job_id": missingID}},
		{"taimux_job_cancel", map[string]any{"job_id": missingID}},
		{"taimux_job_wait", map[string]any{"job_id": missingID, "timeout_ms": 0}},
	} {
		params, _ := json.Marshal(map[string]any{"name": tc.tool, "arguments": tc.args})
		r := srv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage("3"), Method: "tools/call", Params: params})
		res := r.Result.(CallToolResult)
		if !res.IsError || len(res.Content) == 0 {
			t.Fatalf("%s expected error result, got %+v", tc.tool, res)
		}
		var appErr app.Error
		if err := json.Unmarshal([]byte(res.Content[0].Text), &appErr); err != nil {
			t.Fatalf("%s expected JSON error, got %q", tc.tool, res.Content[0].Text)
		}
		if appErr.Code != "job_not_found" || strings.Contains(appErr.Message, "/tmp/") {
			t.Fatalf("%s expected sanitized job_not_found, got %+v", tc.tool, appErr)
		}
	}

	// buildCaptureToolResult always appends a structured error block when callErr != nil.
	capRes := &tmux.CaptureResult{Session: "demo", Text: "partial", Cols: 80, Rows: 24}
	outRes := srv.buildCaptureToolResult(capRes, false, false, "", 0, errors.New("plain timeout"))
	if !outRes.IsError || len(outRes.Content) != 2 {
		t.Fatalf("expected IsError=true and 2 content blocks, got %+v", outRes)
	}
	if !strings.Contains(outRes.Content[1].Text, "plain timeout") {
		t.Fatalf("expected error text block to contain error details, got %q", outRes.Content[1].Text)
	}
}

func TestMCPExecPartialErrorBlockAndJobWaitZeroTimeout(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-mcp-partial-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Tmux.Socket = socket
	srv := NewServer(cfg, client)
	t.Cleanup(func() { _ = srv.Service.KillAll(ctx) })

	if _, err := srv.Service.Start(ctx, tmux.StartOptions{
		Name:    "dev",
		Cols:    80,
		Rows:    24,
		WorkDir: t.TempDir(),
		Command: []string{"/bin/sh"},
	}); err != nil {
		t.Fatalf("start dev failed: %v", err)
	}

	// Timed-out taimux_exec returns IsError=true with 2 blocks: ExecResult + structured error.
	execResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("10"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_exec","arguments":{"name":"dev","command":"sleep 0.4; printf DONE_ZERO","timeout_ms":100}}`),
	})
	execRes, ok := execResp.Result.(CallToolResult)
	if !ok || !execRes.IsError || len(execRes.Content) != 2 {
		t.Fatalf("expected IsError=true with 2 content blocks on timed-out exec, got %+v", execResp)
	}
	var partial tmux.ExecResult
	if err := json.Unmarshal([]byte(execRes.Content[0].Text), &partial); err != nil || partial.JobID == "" || !partial.TimedOut {
		t.Fatalf("expected partial ExecResult with job_id and timed_out=true, got %q (err=%v)", execRes.Content[0].Text, err)
	}
	var errBlock app.Error
	if err := json.Unmarshal([]byte(execRes.Content[1].Text), &errBlock); err != nil || errBlock.Message == "" {
		t.Fatalf("expected structured error block as 2nd content block, got %q (err=%v)", execRes.Content[1].Text, err)
	}

	// Explicit timeout_ms: 0 on taimux_job_wait waits indefinitely until the job completes.
	waitParams, _ := json.Marshal(map[string]any{
		"name":      "taimux_job_wait",
		"arguments": map[string]any{"job_id": partial.JobID, "timeout_ms": 0},
	})
	waitResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("11"),
		Method:  "tools/call",
		Params:  waitParams,
	})
	waitRes, ok := waitResp.Result.(CallToolResult)
	if !ok || waitRes.IsError || !strings.Contains(waitRes.Content[0].Text, `"completed"`) {
		t.Fatalf("expected taimux_job_wait(timeout_ms:0) to wait for completion, got %+v", waitResp)
	}
}
