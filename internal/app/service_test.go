package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/adev/taimux/internal/app"
	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/mcp"
	"github.com/adev/taimux/internal/tmux"
)

func TestServiceSessionIdentityAcrossTransports(t *testing.T) {
	ctx := context.Background()
	namespace := fmt.Sprintf("taimux-app-%d", time.Now().UnixNano())
	c1, err := tmux.NewClient("", namespace)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := tmux.NewClient("", namespace)
	if err != nil {
		t.Fatal(err)
	}
	service := app.New(c1)
	t.Cleanup(func() { _ = service.KillAll(ctx) })
	started, err := service.Start(ctx, tmux.StartOptions{Name: "dev", WorkDir: t.TempDir(), Command: []string{"/bin/sh"}})
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(config.Default(), c2)
	resolved, err := server.Service.Session(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.ID != started.ID || resolved.ID == "" || resolved.Protection != started.Protection {
		t.Fatalf("transport identities differ: start=%+v resolved=%+v", started, resolved)
	}
	_, cliErr := service.Session(ctx, "missing")
	appErr, ok := cliErr.(*app.Error)
	if !ok || appErr.Code != "session_not_found" {
		t.Fatalf("unexpected service error: %v", cliErr)
	}
	resp := server.HandleRequest(ctx, mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: json.RawMessage(`{"name":"taimux_exec","arguments":{"name":"missing","command":"echo never"}}`)})
	result, ok := resp.Result.(mcp.CallToolResult)
	if !ok || !result.IsError || len(result.Content) != 1 {
		t.Fatalf("unexpected MCP error: %+v", resp)
	}
	var mcpErr app.Error
	if err := json.Unmarshal([]byte(result.Content[0].Text), &mcpErr); err != nil {
		t.Fatal(err)
	}
	if mcpErr.Code != appErr.Code {
		t.Fatalf("transport error codes differ: %+v %+v", appErr, mcpErr)
	}
}
