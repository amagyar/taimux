package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/mcp"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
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

func TestServiceSessionEndedAndRecordingFallback(t *testing.T) {
	ctx := context.Background()
	namespace := fmt.Sprintf("taimux-ended-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", namespace)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Recording.OutputDir = t.TempDir()
	service := app.NewWithConfig(c, cfg)
	t.Cleanup(func() { _ = service.KillAll(ctx) })

	// 1. Start a --keep session that exits with code 9.
	if _, err := service.Start(ctx, tmux.StartOptions{
		Name:    "kept9",
		Cols:    80,
		Rows:    24,
		WorkDir: t.TempDir(),
		Keep:    true,
		Command: []string{"/bin/sh", "-c", "echo bye9; exit 9"},
	}); err != nil {
		t.Fatalf("Start kept9 failed: %v", err)
	}

	var capRes *tmux.CaptureResult
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		res, err := service.Capture(ctx, tmux.CaptureOptions{Session: "kept9"})
		if err != nil {
			t.Fatalf("Capture kept9 failed: %v", err)
		}
		if res.PaneDead {
			capRes = res
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if capRes == nil || !capRes.PaneDead || capRes.ExitCode == nil || *capRes.ExitCode != 9 {
		t.Fatalf("expected kept9 capture to preserve PaneDead=true ExitCode=9, got %+v", capRes)
	}

	// Send, Mouse, Wait all return app.Error{Code: "session_ended"}.
	txt := "hello"
	_, sendErr := service.Send(ctx, tmux.SendOptions{Session: "kept9", Text: &txt, Enter: true})
	var appErr *app.Error
	if !errors.As(sendErr, &appErr) || appErr.Code != "session_ended" || !strings.Contains(appErr.Message, "exit 9") {
		t.Fatalf("expected session_ended (exit 9) from Send, got %v", sendErr)
	}

	_, mouseErr := service.Mouse(ctx, tmux.MouseOptions{Session: "kept9", Action: tmux.MouseActionClick, Col: 1, Row: 1})
	appErr = nil
	if !errors.As(mouseErr, &appErr) || appErr.Code != "session_ended" {
		t.Fatalf("expected session_ended from Mouse, got %v", mouseErr)
	}

	waitRes, waitErr := service.Wait(ctx, tmux.WaitOptions{Session: "kept9", Settle: 2 * time.Second, Timeout: 5 * time.Second})
	appErr = nil
	if !errors.As(waitErr, &appErr) || appErr.Code != "session_ended" {
		t.Fatalf("expected session_ended from Wait, got %v", waitErr)
	}
	if waitRes == nil || !strings.Contains(waitRes.Text, "bye9") {
		t.Fatalf("expected Wait to still return final screen, got %+v", waitRes)
	}

	// 2. Non-kept vanished session with a recording ending in session_exit reports session_ended.
	rec, err := recorder.InitRun(cfg.Recording.OutputDir, recorder.InitOptions{
		Namespace:  namespace,
		SessionID:  "gone-id",
		Session:    "vanished",
		Cols:       80,
		Rows:       24,
		IntervalMs: 100,
	})
	if err != nil {
		t.Fatalf("InitRun failed: %v", err)
	}
	exitCode := 13
	if _, err := rec.RecordExitWithCodeIfNeeded(cfg.Screenshot, &exitCode); err != nil {
		t.Fatalf("RecordExitWithCodeIfNeeded failed: %v", err)
	}

	for name, callErr := range map[string]error{
		"Capture": func() error { _, e := service.Capture(ctx, tmux.CaptureOptions{Session: "vanished"}); return e }(),
		"Wait":    func() error { _, e := service.Wait(ctx, tmux.WaitOptions{Session: "vanished", For: 50 * time.Millisecond}); return e }(),
		"Send":    func() error { _, e := service.Send(ctx, tmux.SendOptions{Session: "vanished", Text: &txt}); return e }(),
	} {
		var gotErr *app.Error
		if !errors.As(callErr, &gotErr) || gotErr.Code != "session_ended" || !strings.Contains(gotErr.Message, "exit 13") {
			t.Fatalf("%s on vanished recorded session: expected session_ended (exit 13), got %v", name, callErr)
		}
	}

	// Text-only MCP taimux_capture with region (no screenshot) preserves session_ended rather than running screenshot validation.
	mcpSrv := mcp.NewServer(cfg, c)
	mcpResp := mcpSrv.HandleRequest(ctx, mcp.Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("99"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"taimux_capture","arguments":{"name":"vanished","region":"0,0,40,10"}}`),
	})
	mcpRes, ok := mcpResp.Result.(mcp.CallToolResult)
	if !ok || !mcpRes.IsError || len(mcpRes.Content) == 0 {
		t.Fatalf("expected MCP error for text-only region capture on vanished session, got %+v", mcpResp)
	}
	var mcpAppErr app.Error
	if err := json.Unmarshal([]byte(mcpRes.Content[0].Text), &mcpAppErr); err != nil {
		t.Fatalf("expected structured app.Error JSON, got %q", mcpRes.Content[0].Text)
	}
	if mcpAppErr.Code != "session_ended" || !strings.Contains(mcpAppErr.Message, "exit 13") {
		t.Fatalf("expected session_ended (exit 13) for text-only region capture, got %+v", mcpAppErr)
	}
}

func TestBusyShellErrorIsCommandNeutral(t *testing.T) {
	ctx := context.Background()
	namespace := fmt.Sprintf("taimux-busycopy-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", namespace)
	if err != nil {
		t.Fatal(err)
	}
	service := app.New(c)
	t.Cleanup(func() { _ = service.KillAll(ctx) })

	if _, err := service.Start(ctx, tmux.StartOptions{
		Name:    "tui",
		Cols:    80,
		Rows:    24,
		WorkDir: t.TempDir(),
		Command: []string{"/bin/sleep", "30"},
	}); err != nil {
		t.Fatalf("Start tui failed: %v", err)
	}

	_, err = service.Submit(ctx, app.SubmitOptions{Session: "tui", Command: "echo hi"})
	var appErr *app.Error
	if !errors.As(err, &appErr) || appErr.Code != "unsupported_shell" {
		t.Fatalf("expected unsupported_shell error, got %v", err)
	}
	if strings.HasPrefix(appErr.Message, "exec ") {
		t.Fatalf("expected command-neutral message (not starting with 'exec '), got %q", appErr.Message)
	}
	if !strings.Contains(appErr.Message, "requires an idle sh/bash/zsh shell") || !strings.Contains(appErr.Message, "foreground:") {
		t.Fatalf("expected foreground process detail in message, got %q", appErr.Message)
	}
}

func TestServiceKillByID(t *testing.T) {
	ctx := context.Background()
	namespace := fmt.Sprintf("taimux-killbyid-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", namespace)
	if err != nil {
		t.Fatal(err)
	}
	service := app.New(c)
	t.Cleanup(func() { _ = service.KillAll(ctx) })

	first, err := service.Start(ctx, tmux.StartOptions{
		Name:    "worker",
		Cols:    80,
		Rows:    24,
		WorkDir: t.TempDir(),
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start first failed: %v", err)
	}

	// Wrong ID must fail with identity_mismatch and leave session running.
	err = service.KillByID(ctx, "worker", "wrong-id")
	var appErr *app.Error
	if !errors.As(err, &appErr) || appErr.Code != "identity_mismatch" {
		t.Fatalf("expected identity_mismatch for wrong ID, got %v", err)
	}
	if _, err := service.Session(ctx, "worker"); err != nil {
		t.Fatalf("wrong ID killed active session: %v", err)
	}

	// Matching ID terminates the session cleanly.
	if err := service.KillByID(ctx, "worker", first.ID); err != nil {
		t.Fatalf("KillByID matching ID failed: %v", err)
	}
	if _, err := service.Session(ctx, "worker"); err == nil {
		t.Fatalf("expected first session to be gone after KillByID")
	}

	// Recycled session with the same display name must not be killed by first.ID.
	second, err := service.Start(ctx, tmux.StartOptions{
		Name:    "worker",
		Cols:    80,
		Rows:    24,
		WorkDir: t.TempDir(),
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatalf("Start second failed: %v", err)
	}
	if second.ID == first.ID {
		t.Fatalf("expected recycled session to have a distinct immutable ID")
	}
	appErr = nil
	err = service.KillByID(ctx, "worker", first.ID)
	if !errors.As(err, &appErr) || appErr.Code != "identity_mismatch" {
		t.Fatalf("expected identity_mismatch for stale ID on recycled session, got %v", err)
	}
	if _, err := service.Session(ctx, "worker"); err != nil {
		t.Fatalf("stale ID killed recycled replacement session: %v", err)
	}
}
