package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/mcp"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestCLIJobsCrossMCPAndNonzeroJSONExit(t *testing.T) {
	socket := fmt.Sprintf("taimux-cli-jobs-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _, _ = executeCLI("--socket", socket, "kill", "--all") })
	run := func(args ...string) string {
		t.Helper()
		out, stderr, err := executeCLI(append([]string{"--socket", socket}, args...)...)
		if err != nil {
			t.Fatalf("%q: %v %s", args, err, stderr)
		}
		return out
	}
	run("start", "dev", "--", "/bin/sh")
	var job app.Job
	if err := json.Unmarshal([]byte(run("job", "submit", "dev", "printf first; sleep 0.2; printf tail")), &job); err != nil {
		t.Fatal(err)
	}
	c, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Tmux.Socket = socket
	srv := mcp.NewServer(cfg, c)
	call := func(name string, args any) mcp.CallToolResult {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
		response := srv.HandleRequest(context.Background(), mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
		result, ok := response.Result.(mcp.CallToolResult)
		if !ok || result.IsError {
			t.Fatalf("MCP %s failed: %+v", name, response)
		}
		return result
	}
	call("taimux_job_wait", map[string]any{"job_id": job.ID, "timeout_ms": 3000})
	result := call("taimux_job_output", map[string]any{"job_id": job.ID})
	var page app.JobOutput
	if err := json.Unmarshal([]byte(result.Content[0].Text), &page); err != nil {
		t.Fatal(err)
	}
	if page.Text != "firsttail" || page.JobID != job.ID {
		t.Fatalf("CLI/MCP job mismatch: %+v", page)
	}
	if out := run("job", "output", job.ID, "--format", "text"); out != page.Text {
		t.Fatalf("CLI/MCP output differs: %q", out)
	}
	result = call("taimux_job_submit", map[string]any{"name": "dev", "command": "printf mcp-submitted"})
	if err := json.Unmarshal([]byte(result.Content[0].Text), &job); err != nil {
		t.Fatal(err)
	}
	run("job", "wait", job.ID, "--timeout", "3s")
	if out := run("job", "output", job.ID, "--format", "text"); out != "mcp-submitted" {
		t.Fatalf("MCP submission not visible to CLI: %q", out)
	}
	result = call("taimux_job_submit", map[string]any{"name": "dev", "command": "read -r answer; printf 'VALUE=%s' \"$answer\""})
	if err = json.Unmarshal([]byte(result.Content[0].Text), &job); err != nil {
		t.Fatal(err)
	}
	call("taimux_send", map[string]any{"name": "dev", "text": "Enter", "enter": true, "job_id": job.ID})
	run("job", "wait", job.ID, "--timeout", "3s")
	if output := run("job", "output", job.ID, "--format", "text"); !strings.Contains(output, "VALUE=Enter") {
		t.Fatalf("MCP literal mode interpreted a key name: %q", output)
	}
	out, _, err := executeCLI("--socket", socket, "exec", "dev", "sh -c 'echo fail >&2; exit 42'", "--format", "json")
	var exitErr *ExitCodeError
	if !errors.As(err, &exitErr) || exitErr.Code != 42 {
		t.Fatalf("JSON exit code not propagated: %v (%s)", err, out)
	}
	var execResult tmux.ExecResult
	if err = json.Unmarshal([]byte(out), &execResult); err != nil {
		t.Fatal(err)
	}
	if execResult.ExitCode != 42 || !strings.Contains(execResult.Output, "fail") {
		t.Fatalf("nonzero result: %+v", execResult)
	}
}

func TestCLILiteralAndAssociatedJobInput(t *testing.T) {
	socket := fmt.Sprintf("taimux-cli-input-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.KillAll(context.Background()) })
	service := app.New(c)
	if _, err = service.Start(context.Background(), tmux.StartOptions{Name: "dev", WorkDir: t.TempDir(), Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Tmux.Socket = socket
	srv := mcp.NewServer(cfg, c)
	var lastCompletedJobID string
	for _, literal := range []string{"Enter", "C-c", "-X", "hé界🙂"} {
		job, err := service.Submit(context.Background(), app.SubmitOptions{Session: "dev", Command: "read -r answer; printf 'ANSWER=%s' \"$answer\""})
		if err != nil {
			t.Fatal(err)
		}
		// Unrelated send (omitted job-id) is rejected as session_busy.
		if out, _, err := executeCLI("--socket", socket, "send", "dev", "--text", literal, "--enter", "--format", "json"); err == nil {
			t.Fatal("unrelated input accepted while job owns pane")
		} else {
			var busy app.Error
			if jsonErr := json.Unmarshal([]byte(out), &busy); jsonErr != nil || busy.Code != "session_busy" || busy.JobID != job.ID {
				t.Fatalf("expected structured session_busy with owning job ID, got out=%q err=%v", out, err)
			}
		}
		// Non-empty mismatched job-id is rejected without injecting input.
		mismatchedID := strings.Split(job.ID, ".")[0] + "." + strings.Repeat("0", 32)
		if out, _, err := executeCLI("--socket", socket, "send", "dev", "--text", "WRONG", "--enter", "--job-id", mismatchedID, "--format", "json"); err == nil {
			t.Fatal("mismatched job_id accepted while job owns pane")
		} else {
			var busy app.Error
			if jsonErr := json.Unmarshal([]byte(out), &busy); jsonErr != nil || busy.Code != "session_busy" || busy.JobID != job.ID {
				t.Fatalf("expected session_busy on mismatched job_id, got out=%q err=%v", out, err)
			}
		}
		// Unrelated CLI click and MCP mouse are rejected as session_busy while job owns pane.
		if out, _, err := executeCLI("--socket", socket, "click", "dev", "2", "2", "--format", "json"); err == nil {
			t.Fatal("unrelated click accepted while job owns pane")
		} else {
			var busy app.Error
			if jsonErr := json.Unmarshal([]byte(out), &busy); jsonErr != nil || busy.Code != "session_busy" || busy.JobID != job.ID {
				t.Fatalf("expected session_busy on click, got out=%q err=%v", out, err)
			}
		}
		mouseParams, _ := json.Marshal(map[string]any{"name": "taimux_mouse", "arguments": map[string]any{"name": "dev", "col": 2, "row": 2, "job_id": mismatchedID}})
		mouseResp := srv.HandleRequest(context.Background(), mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: mouseParams})
		if mouseRes, ok := mouseResp.Result.(mcp.CallToolResult); !ok || !mouseRes.IsError || !strings.Contains(mouseRes.Content[0].Text, `"session_busy"`) || !strings.Contains(mouseRes.Content[0].Text, job.ID) {
			t.Fatalf("expected MCP mouse session_busy on mismatched job_id, got %+v", mouseResp)
		}
		// Matching job_id on MCP mouse succeeds while job owns pane.
		okMouseParams, _ := json.Marshal(map[string]any{"name": "taimux_mouse", "arguments": map[string]any{"name": "dev", "col": 2, "row": 2, "job_id": job.ID}})
		okMouseResp := srv.HandleRequest(context.Background(), mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("2"), Method: "tools/call", Params: okMouseParams})
		if okMouseRes, ok := okMouseResp.Result.(mcp.CallToolResult); !ok || okMouseRes.IsError {
			t.Fatalf("expected MCP mouse with matching job_id to succeed, got %+v", okMouseResp)
		}
		if _, stderr, err := executeCLI("--socket", socket, "send", "dev", "--text", literal, "--enter", "--job-id", job.ID); err != nil {
			t.Fatalf("literal %q: %v %s", literal, err, stderr)
		}
		if _, err = service.WaitJob(context.Background(), job.ID, 3*time.Second); err != nil {
			t.Fatal(err)
		}
		page, err := service.Output(context.Background(), job.ID, app.OutputOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(page.Text, "ANSWER="+literal) || strings.Contains(page.Text, "WRONG") {
			t.Fatalf("literal interpreted as keys or mismatched input leaked: %+v", page)
		}
		lastCompletedJobID = job.ID
	}
	// Supplying a stale/mismatched job-id on an idle pane is rejected.
	if out, _, err := executeCLI("--socket", socket, "send", "dev", "--text", "IDLE_WRONG", "--enter", "--job-id", lastCompletedJobID, "--format", "json"); err == nil {
		t.Fatal("stale job_id accepted on idle pane")
	} else {
		var invalidErr app.Error
		if jsonErr := json.Unmarshal([]byte(out), &invalidErr); jsonErr != nil || invalidErr.Code != "invalid_argument" || !strings.Contains(invalidErr.Message, "job_id:") {
			t.Fatalf("expected invalid_argument for stale job_id on idle pane, got out=%q err=%v", out, err)
		}
	}
	// CLI multiline literal text delivered verbatim to a raw TUI/cat session.
	rawDir := t.TempDir()
	rawFile := filepath.Join(rawDir, "multiline.txt")
	if _, err := service.Start(context.Background(), tmux.StartOptions{Name: "raw", WorkDir: rawDir, Command: []string{"/bin/sh", "-c", "stty -echo; cat > multiline.txt"}}); err != nil {
		t.Fatal(err)
	}
	multiline := "line one\nline two\n"
	if _, stderr, err := executeCLI("--socket", socket, "send", "raw", "--text", multiline); err != nil {
		t.Fatalf("CLI multiline literal failed: %v %s", err, stderr)
	}
	deadline := time.Now().Add(time.Second)
	var rawData []byte
	for time.Now().Before(deadline) {
		rawData, _ = os.ReadFile(rawFile)
		if string(rawData) == multiline {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if string(rawData) != multiline {
		t.Fatalf("CLI multiline literal mismatch: got %q want %q", rawData, multiline)
	}
}

func TestCLIAndMCPValidateBeforeInput(t *testing.T) {
	socket := fmt.Sprintf("taimux-invalid-input-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.KillAll(context.Background()) })
	if _, err := c.Start(context.Background(), tmux.StartOptions{Name: "dev", Command: []string{"/bin/cat"}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args  []string
		field string
	}{
		{[]string{"send", "dev", "MUST_NOT_APPEAR", "--enter", "--wait-for", "[", "--format", "json"}, "wait_for:"},
		{[]string{"send", "dev", "MUST_NOT_APPEAR", "--text", "ambiguous", "--enter", "--format", "json"}, "text:"},
		{[]string{"send", "dev", "MUST_NOT_APPEAR", "--enter", "--screenshot", t.TempDir() + "/shot.png", "--region", "0,0,-1,5", "--format", "json"}, "region:"},
		{[]string{"send", "dev", "MUST_NOT_APPEAR", "--enter", "--screenshot", t.TempDir() + "/shot.png", "--scale", "-1", "--format", "json"}, "scale:"},
	} {
		out, _, err := executeCLI(append([]string{"--socket", socket}, tc.args...)...)
		if err == nil {
			t.Fatalf("invalid action accepted: %q", tc.args)
		}
		var appErr app.Error
		if jsonErr := json.Unmarshal([]byte(out), &appErr); jsonErr != nil || appErr.Code != "invalid_argument" || !strings.Contains(appErr.Message, tc.field) {
			t.Fatalf("CLI JSON validation mismatch for %q: out=%q err=%v", tc.args, out, err)
		}
	}
	cfg := config.Default()
	srv := mcp.NewServer(cfg, c)
	for _, args := range []map[string]any{
		{"name": "dev", "text": "MUST_NOT_APPEAR", "enter": true, "wait_for": "["},
		{"name": "dev", "text": "MUST_NOT_APPEAR", "keys": []string{}, "enter": true},
		{"name": "dev", "text": "MUST_NOT_APPEAR", "enter": true, "screenshot": true, "scale": -1},
	} {
		params, _ := json.Marshal(map[string]any{"name": "taimux_send", "arguments": args})
		response := srv.HandleRequest(context.Background(), mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
		result := response.Result.(mcp.CallToolResult)
		if !result.IsError {
			t.Fatalf("MCP invalid action accepted: %+v", args)
		}
	}
	snap, err := c.Capture(context.Background(), tmux.CaptureOptions{Session: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(snap.Text, "MUST_NOT_APPEAR") {
		t.Fatalf("validation injected input: %q", snap.Text)
	}
}
