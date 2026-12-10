package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
)

func requireUnixSocketForMCP(t *testing.T) {
	t.Helper()
	sockPath := filepath.Join("/tmp", fmt.Sprintf("taimux-mcp-check-%d.sock", time.Now().UnixNano()))
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("unix socket bind not permitted: %v", err)
	}
	defer ln.Close()
	c, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("unix socket connect not permitted: %v", err)
	}
	_ = c.Close()
}

func TestMCPInitializeAndToolsList(t *testing.T) {
	cfg := config.Default()
	srv := NewServer(cfg, nil)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC responses (notification ignored), got %d:\n%s", len(lines), out.String())
	}

	// Verify tools/list contains all 8 tools
	for _, wantTool := range []string{
		"taimux_start",
		"taimux_list",
		"taimux_kill",
		"taimux_exec",
		"taimux_send",
		"taimux_mouse",
		"taimux_wait",
		"taimux_capture",
		"taimux_job_submit",
		"taimux_job_status",
		"taimux_job_output",
		"taimux_job_wait",
		"taimux_job_cancel",
	} {
		if !strings.Contains(lines[1], wantTool) {
			t.Errorf("expected tools/list response to contain %q, got: %s", wantTool, lines[1])
		}
	}
}

func TestMCPToolsCallWithScreenshot(t *testing.T) {
	requireUnixSocketForMCP(t)
	socket := fmt.Sprintf("taimux-mcp-%d", time.Now().UnixNano())
	cfg := config.Default()
	cfg.Tmux.Socket = socket

	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	srv := NewServer(cfg, client)

	// 1. Call taimux_start
	startResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_start","arguments":{"name":"mcp-ui","cols":90,"rows":25}}`),
	})
	if startResp.Error != nil {
		t.Fatalf("taimux_start failed: %+v", startResp.Error)
	}

	// 2. Call taimux_exec
	execResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`2`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_exec","arguments":{"name":"mcp-ui","command":"printf '\\033[1;31mMCP_EXEC_OK\\033[0m\\n'"}}`),
	})
	execRes, ok := execResp.Result.(CallToolResult)
	if !ok || execRes.IsError || !strings.Contains(execRes.Content[0].Text, "MCP_EXEC_OK") {
		t.Fatalf("unexpected taimux_exec result: %+v", execResp.Result)
	}

	// 3. Call taimux_capture with screenshot: true, styles: true, and region: "0,0,40,10"
	capResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`3`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_capture","arguments":{"name":"mcp-ui","styles":true,"screenshot":true,"region":"0,0,40,10"}}`),
	})
	capRes, ok := capResp.Result.(CallToolResult)
	if !ok || capRes.IsError {
		t.Fatalf("unexpected taimux_capture result: %+v", capResp.Result)
	}
	if len(capRes.Content) != 2 {
		t.Fatalf("expected 2 content blocks (text + image/png), got %d", len(capRes.Content))
	}
	if capRes.Content[0].Type != "text" || !strings.Contains(capRes.Content[0].Text, "MCP_EXEC_OK") || !strings.Contains(capRes.Content[0].Text, `"styles":`) {
		t.Fatalf("unexpected text content block (expected styles): %+v", capRes.Content[0])
	}
	if capRes.Content[1].Type != "image" || capRes.Content[1].MimeType != "image/png" {
		t.Fatalf("unexpected image content block: %+v", capRes.Content[1])
	}
	pngBytes, err := base64.StdEncoding.DecodeString(capRes.Content[1].Data)
	if err != nil {
		t.Fatalf("failed to decode base64 PNG: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("invalid PNG in MCP image content block: %v", err)
	}
	p := render.GetFontPipeline(cfg.Screenshot.Font, cfg.Screenshot.FontSize)
	if img.Bounds().Dx() != 40*p.CellWidth || img.Bounds().Dy() != 10*p.CellHeight {
		t.Fatalf("expected cropped 40x10 cell PNG (%dx%d), got %dx%d", 40*p.CellWidth, 10*p.CellHeight, img.Bounds().Dx(), img.Bounds().Dy())
	}

	// 3b. Call taimux_wait
	waitResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`35`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_wait","arguments":{"name":"mcp-ui","for_ms":50}}`),
	})
	waitRes, ok := waitResp.Result.(CallToolResult)
	if !ok || waitRes.IsError {
		t.Fatalf("unexpected taimux_wait result: %+v", waitResp.Result)
	}

	// 4. Call taimux_kill
	killResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`4`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_kill","arguments":{"name":"mcp-ui"}}`),
	})
	if killResp.Error != nil {
		t.Fatalf("taimux_kill failed: %+v", killResp.Error)
	}

	// 5. Start a mouse-listening session and invoke taimux_mouse with screenshot: true
	startMouseResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`5`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_start","arguments":{"name":"mcp-mouse","cols":120,"rows":36,"command":"stty -icanon -echo min 1 time 0; printf 'MCP_MOUSE_READY\\n'; cat -u -v"}}`),
	})
	if startMouseResp.Error != nil {
		t.Fatalf("taimux_start mcp-mouse failed: %+v", startMouseResp.Error)
	}
	_ = srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`6`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_capture","arguments":{"name":"mcp-mouse","wait_for":"MCP_MOUSE_READY"}}`),
	})

	mouseResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`7`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_mouse","arguments":{"name":"mcp-mouse","action":"click","col":12,"row":4,"wait_for":"\\^\\[\\[<0;13;5M\\^\\[\\[<0;13;5m","screenshot":true,"ruler":true}}`),
	})
	mouseRes, ok := mouseResp.Result.(CallToolResult)
	if !ok || mouseRes.IsError {
		t.Fatalf("unexpected taimux_mouse result: %+v", mouseResp.Result)
	}
	if len(mouseRes.Content) != 2 {
		t.Fatalf("expected 2 content blocks from taimux_mouse (text + image/png), got %d", len(mouseRes.Content))
	}
	if mouseRes.Content[0].Type != "text" || !strings.Contains(mouseRes.Content[0].Text, "^[[<0;13;5M^[[<0;13;5m") {
		t.Fatalf("unexpected taimux_mouse text block: %+v", mouseRes.Content[0])
	}
	if mouseRes.Content[1].Type != "image" || mouseRes.Content[1].MimeType != "image/png" {
		t.Fatalf("unexpected taimux_mouse image block: %+v", mouseRes.Content[1])
	}
}

func TestMCPKeepAndSessionEnded(t *testing.T) {
	socket := fmt.Sprintf("taimux-mcp-keep-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})

	srv := NewServer(config.Default(), client)

	startResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_start","arguments":{"name":"keptmcp","cols":80,"rows":12,"command":"echo MCP_BOOM; exit 5","keep":true}}`),
	})
	startRes, ok := startResp.Result.(CallToolResult)
	if !ok || startRes.IsError {
		t.Fatalf("taimux_start keep failed: %+v", startResp)
	}

	var capParsed tmux.CaptureResult
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		capResp := srv.HandleRequest(ctx, Request{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`2`),
			Method:  "tools/call",
			Params:  json.RawMessage(`{"name":"taimux_capture","arguments":{"name":"keptmcp"}}`),
		})
		capRes, ok := capResp.Result.(CallToolResult)
		if !ok || capRes.IsError || len(capRes.Content) == 0 {
			t.Fatalf("taimux_capture failed: %+v", capResp)
		}
		if err := json.Unmarshal([]byte(capRes.Content[0].Text), &capParsed); err != nil {
			t.Fatalf("unmarshal capture result: %v (%s)", err, capRes.Content[0].Text)
		}
		if capParsed.PaneDead {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !capParsed.PaneDead || capParsed.ExitCode == nil || *capParsed.ExitCode != 5 || !strings.Contains(capParsed.Text, "MCP_BOOM") {
		t.Fatalf("expected taimux_capture to return pane_dead=true, exit_code=5, MCP_BOOM, got: %+v", capParsed)
	}

	listResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`3`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_list","arguments":{}}`),
	})
	listRes, ok := listResp.Result.(CallToolResult)
	if !ok || listRes.IsError || len(listRes.Content) == 0 {
		t.Fatalf("taimux_list failed: %+v", listResp)
	}
	var listed []tmux.SessionInfo
	if err := json.Unmarshal([]byte(listRes.Content[0].Text), &listed); err != nil {
		t.Fatalf("unmarshal list result: %v", err)
	}
	if len(listed) != 1 || !listed[0].PaneDead || listed[0].ExitCode == nil || *listed[0].ExitCode != 5 {
		t.Fatalf("expected taimux_list to include pane_dead and exit_code 5, got: %+v", listed)
	}

	sendResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`4`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_send","arguments":{"name":"keptmcp","text":"hi","enter":true}}`),
	})
	sendRes, ok := sendResp.Result.(CallToolResult)
	if !ok || !sendRes.IsError || len(sendRes.Content) == 0 {
		t.Fatalf("expected taimux_send on dead pane to return IsError=true, got: %+v", sendResp)
	}
	var sendErrObj struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(sendRes.Content[0].Text), &sendErrObj); err != nil {
		t.Fatalf("unmarshal send error: %v (%s)", err, sendRes.Content[0].Text)
	}
	if sendErrObj.Code != "session_ended" || !strings.Contains(sendErrObj.Message, "exit 5") {
		t.Fatalf("expected session_ended (exit 5) from taimux_send, got: %+v", sendErrObj)
	}

	// Mid-wait pane exit on taimux_wait aborts promptly and returns both final capture and session_ended error block.
	midStartResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`5`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_start","arguments":{"name":"midmcp","cols":80,"rows":12,"command":"echo MCP_WAIT_START; sleep 0.25; echo MCP_WAIT_CRASH; exit 11","keep":true}}`),
	})
	if midStartRes, ok := midStartResp.Result.(CallToolResult); !ok || midStartRes.IsError {
		t.Fatalf("taimux_start midmcp failed: %+v", midStartResp)
	}
	waitStarted := time.Now()
	waitResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`6`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_wait","arguments":{"name":"midmcp","settle_ms":5000,"timeout_ms":15000}}`),
	})
	if elapsed := time.Since(waitStarted); elapsed > 4*time.Second {
		t.Fatalf("expected taimux_wait to abort promptly on pane exit, took %s", elapsed)
	}
	waitRes, ok := waitResp.Result.(CallToolResult)
	if !ok || !waitRes.IsError || len(waitRes.Content) < 2 {
		t.Fatalf("expected IsError=true with capture + session_ended blocks from taimux_wait, got: %+v", waitResp)
	}
	var waitCap tmux.CaptureResult
	if err := json.Unmarshal([]byte(waitRes.Content[0].Text), &waitCap); err != nil {
		t.Fatalf("unmarshal wait capture block: %v (%s)", err, waitRes.Content[0].Text)
	}
	if !waitCap.PaneDead || waitCap.ExitCode == nil || *waitCap.ExitCode != 11 || !strings.Contains(waitCap.Text, "MCP_WAIT_CRASH") {
		t.Fatalf("unexpected wait capture block: %+v", waitCap)
	}
	var waitErrObj struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(waitRes.Content[1].Text), &waitErrObj); err != nil {
		t.Fatalf("unmarshal wait error block: %v (%s)", err, waitRes.Content[1].Text)
	}
	if waitErrObj.Code != "session_ended" || !strings.Contains(waitErrObj.Message, "exit 11") {
		t.Fatalf("expected session_ended (exit 11) in wait error block, got: %+v", waitErrObj)
	}
}

func TestMCPEnterDelayAndWaitForGone(t *testing.T) {
	socket := fmt.Sprintf("taimux-mcp-ed-wfg-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})
	srv := NewServer(config.Default(), client)

	if resp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_start","arguments":{"name":"mcptui","cols":80,"rows":12,"command":"/bin/sh"}}`),
	}); resp.Result.(CallToolResult).IsError {
		t.Fatalf("taimux_start failed: %+v", resp)
	}

	// Negative enter_delay fails validation.
	badResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_send","arguments":{"name":"mcptui","text":"echo NO","enter":true,"enter_delay":"-5ms"}}`),
	})
	if res := badResp.Result.(CallToolResult); !res.IsError || !strings.Contains(res.Content[0].Text, "enter_delay") {
		t.Fatalf("expected enter_delay validation error, got: %+v", badResp)
	}

	// Positive enter_delay + wait_for_gone.
	start := time.Now()
	sendResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`3`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_send","arguments":{"name":"mcptui","text":"printf '\\033[2J\\033[HThinking...\\n'; sleep 0.8; printf '\\033[2J\\033[HMCP_DONE\\n'","enter":true,"enter_delay":"150ms","wait_for":"Thinking\\.\\.\\.","timeout_ms":5000}}`),
	})
	if res := sendResp.Result.(CallToolResult); res.IsError {
		t.Fatalf("taimux_send with enter_delay failed: %+v", res)
	}
	if time.Since(start) < 130*time.Millisecond {
		t.Fatalf("expected enter_delay 150ms to pause >= 130ms")
	}

	waitResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`4`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_wait","arguments":{"name":"mcptui","wait_for_gone":"Thinking\\.\\.\\.","settle_ms":100,"timeout_ms":5000}}`),
	})
	waitRes := waitResp.Result.(CallToolResult)
	if waitRes.IsError || !strings.Contains(waitRes.Content[0].Text, "MCP_DONE") || strings.Contains(waitRes.Content[0].Text, "Thinking...") {
		t.Fatalf("unexpected taimux_wait wait_for_gone result: %+v", waitRes)
	}
}

func TestMCPCaptureTrimAndTextRegion(t *testing.T) {
	socket := fmt.Sprintf("taimux-mcp-trim-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})
	srv := NewServer(config.Default(), client)

	if resp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_start","arguments":{"name":"mcpbox","cols":80,"rows":12,"command":"/bin/sh"}}`),
	}); resp.Result.(CallToolResult).IsError {
		t.Fatalf("taimux_start failed: %+v", resp)
	}

	if resp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_send","arguments":{"name":"mcpbox","text":"printf '\\033[2J\\033[H┌──────────────┐                        │ RIGHT_PANEL\\n│ MCP_MAIN_TXT │                        │ RIGHT_2\\n└──────────────┘                        │ RIGHT_3\\n'","enter":true,"wait_for":"MCP_MAIN_TXT"}}`),
	}); resp.Result.(CallToolResult).IsError {
		t.Fatalf("taimux_send failed: %+v", resp)
	}

	capResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`3`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_capture","arguments":{"name":"mcpbox","region":"0,0,30,5","trim":true}}`),
	})
	capRes := capResp.Result.(CallToolResult)
	if capRes.IsError {
		t.Fatalf("taimux_capture with region+trim failed: %+v", capRes)
	}
	var parsed tmux.CaptureResult
	if err := json.Unmarshal([]byte(capRes.Content[0].Text), &parsed); err != nil {
		t.Fatalf("unmarshal capture: %v", err)
	}
	if !strings.Contains(parsed.Text, "MCP_MAIN_TXT") || strings.Contains(parsed.Text, "RIGHT_PANEL") || strings.Contains(parsed.Text, "┌──") {
		t.Fatalf("unexpected MCP region+trim text:\n%q", parsed.Text)
	}
}

func TestMCPMouseMatch(t *testing.T) {
	socket := fmt.Sprintf("taimux-mcp-match-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		_ = client.KillAll(ctx)
	})
	srv := NewServer(config.Default(), client)

	if resp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_start","arguments":{"name":"mcpmatch","cols":80,"rows":12,"command":"stty -icanon -echo min 1 time 0; printf 'Top\\n  Ask anything...\\n'; cat -u -v"}}`),
	}); resp.Result.(CallToolResult).IsError {
		t.Fatalf("taimux_start failed: %+v", resp)
	}
	if resp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_capture","arguments":{"name":"mcpmatch","wait_for":"Ask anything\\.\\.\\.","timeout_ms":3000}}`),
	}); resp.Result.(CallToolResult).IsError {
		t.Fatalf("wait capture failed: %+v", resp)
	}

	// Reject combining match with col/row.
	badResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`3`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_mouse","arguments":{"name":"mcpmatch","action":"click","col":1,"row":1,"match":"Ask"}}`),
	})
	if res := badResp.Result.(CallToolResult); !res.IsError || !strings.Contains(res.Content[0].Text, "match") {
		t.Fatalf("expected conflict error when combining match and col/row, got: %+v", badResp)
	}

	// "  Ask anything..." is at 0-based (2, 1) -> 1-based SGR (3, 2).
	clickResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`4`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_mouse","arguments":{"name":"mcpmatch","action":"click","match":"Ask anything\\.\\.\\.","wait_for":"\\^\\[\\[<0;3;2M\\^\\[\\[<0;3;2m","timeout_ms":3000}}`),
	})
	clickRes := clickResp.Result.(CallToolResult)
	if clickRes.IsError || !strings.Contains(clickRes.Content[0].Text, "^[[<0;3;2M^[[<0;3;2m") {
		t.Fatalf("unexpected taimux_mouse match result: %+v", clickRes)
	}
}

func TestMCPResizeTool(t *testing.T) {
	socket := fmt.Sprintf("taimux-mcp-resize-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	ctx := context.Background()
	t.Cleanup(func() { _ = client.KillAll(ctx) })
	srv := NewServer(config.Default(), client)

	// 1. tools/list exposes taimux_resize.
	found := false
	for _, def := range ToolDefinitions() {
		if def.Name == "taimux_resize" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected ToolDefinitions to register taimux_resize")
	}

	if resp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_start","arguments":{"name":"mcprsz","cols":100,"rows":30,"command":"/bin/sh"}}`),
	}); resp.Result.(CallToolResult).IsError {
		t.Fatalf("taimux_start failed: %+v", resp)
	}

	rszResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_resize","arguments":{"name":"mcprsz","cols":80,"rows":24}}`),
	})
	rszRes := rszResp.Result.(CallToolResult)
	if rszRes.IsError {
		t.Fatalf("taimux_resize failed: %+v", rszRes)
	}
	var info tmux.SessionInfo
	if err := json.Unmarshal([]byte(rszRes.Content[0].Text), &info); err != nil {
		t.Fatalf("unmarshal resize info: %v", err)
	}
	if info.Cols != 80 || info.Rows != 24 {
		t.Fatalf("expected resized 80x24, got %+v", info)
	}

	capResp := srv.HandleRequest(ctx, Request{
		JSONRPC: "2.0", ID: json.RawMessage(`3`), Method: "tools/call",
		Params: json.RawMessage(`{"name":"taimux_capture","arguments":{"name":"mcprsz"}}`),
	})
	var capRes tmux.CaptureResult
	if err := json.Unmarshal([]byte(capResp.Result.(CallToolResult).Content[0].Text), &capRes); err != nil {
		t.Fatalf("unmarshal capture: %v", err)
	}
	if capRes.Cols != 80 || capRes.Rows != 24 {
		t.Fatalf("expected capture 80x24 after taimux_resize, got %dx%d", capRes.Cols, capRes.Rows)
	}
}
