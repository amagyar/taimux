package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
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
	var capMap map[string]any
	if err := json.Unmarshal([]byte(capRes.Content[0].Text), &capMap); err != nil {
		t.Fatal(err)
	}
	if w, ok := capMap["watchers"]; !ok || w != float64(0) {
		t.Fatalf("expected capture JSON to report watchers=0, got %+v (%s)", w, capRes.Content[0].Text)
	}

	listParams, _ := json.Marshal(map[string]any{"name": "taimux_list", "arguments": map[string]any{}})
	listRes := liveSrv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`5`), Method: "tools/call", Params: listParams}).Result.(CallToolResult)
	if listRes.IsError {
		t.Fatalf("list failed: %+v", listRes)
	}
	var listItems []map[string]any
	if err := json.Unmarshal([]byte(listRes.Content[0].Text), &listItems); err != nil {
		t.Fatal(err)
	}
	if len(listItems) != 1 {
		t.Fatalf("expected 1 session in list, got %d", len(listItems))
	}
	if w, ok := listItems[0]["watchers"]; !ok || w != float64(0) {
		t.Fatalf("expected list JSON to report watchers=0, got %+v (%s)", w, listRes.Content[0].Text)
	}
}

func TestMCPRequireWatcherGateEndToEnd(t *testing.T) {
	requireUnixSocketForMCP(t)
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-mcp-wgate-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	cfg := config.Default()
	cfg.MCP.RequireWatcher = true
	srv := NewServer(cfg, client)

	callTool := func(id int, name string, args map[string]any) CallToolResult {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
		resp := srv.HandleRequest(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(fmt.Sprintf("%d", id)), Method: "tools/call", Params: params})
		res, ok := resp.Result.(CallToolResult)
		if !ok {
			t.Fatalf("%s unexpected response: %+v", name, resp)
		}
		return res
	}

	assertNoWatcher := func(t *testing.T, res CallToolResult, label string) {
		t.Helper()
		if !res.IsError || len(res.Content) == 0 {
			t.Fatalf("%s expected no_watcher error, got %+v", label, res)
		}
		var errObj struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal([]byte(res.Content[0].Text), &errObj); err != nil {
			t.Fatalf("%s unmarshal error: %v (%s)", label, err, res.Content[0].Text)
		}
		if errObj.Code != "no_watcher" {
			t.Fatalf("%s expected code=no_watcher, got %+v (%s)", label, errObj, res.Content[0].Text)
		}
	}

	// 1. Start session with mcp.require_watcher: true.
	if res := callTool(1, "taimux_start", map[string]any{"name": "gated", "command": "/bin/sh"}); res.IsError {
		t.Fatalf("start gated failed: %+v", res)
	}

	// 2. Without any watcher, exec, send, mouse, and job_submit MUST all fail with no_watcher.
	assertNoWatcher(t, callTool(2, "taimux_exec", map[string]any{"name": "gated", "command": "echo SHOULD_NOT_RUN_EXEC"}), "exec unwatched")
	assertNoWatcher(t, callTool(3, "taimux_send", map[string]any{"name": "gated", "text": "echo SHOULD_NOT_RUN_SEND", "enter": true}), "send unwatched")
	assertNoWatcher(t, callTool(4, "taimux_job_submit", map[string]any{"name": "gated", "command": "echo SHOULD_NOT_RUN_JOB"}), "job_submit unwatched")
	assertNoWatcher(t, callTool(12, "taimux_mouse", map[string]any{"name": "gated", "action": "click", "col": 1, "row": 1}), "mouse click unwatched")
	assertNoWatcher(t, callTool(13, "taimux_mouse", map[string]any{"name": "gated", "action": "scroll", "col": 1, "row": 1, "scroll_direction": "down"}), "mouse scroll unwatched")

	// Verify none of the rejected inputs reached the pane.
	capUnwatched := callTool(5, "taimux_capture", map[string]any{"name": "gated"})
	if capUnwatched.IsError {
		t.Fatalf("capture unwatched failed: %+v", capUnwatched)
	}
	if strings.Contains(capUnwatched.Content[0].Text, "SHOULD_NOT_RUN") {
		t.Fatalf("rejected input leaked into pane: %s", capUnwatched.Content[0].Text)
	}

	// 3. Attach a real read-only human watcher.
	if err := client.ConfigureWatchMode(ctx, "gated"); err != nil {
		t.Fatalf("ConfigureWatchMode failed: %v", err)
	}
	roCtx, roCancel := context.WithCancel(ctx)
	defer roCancel()
	attachArgs := append([]string{client.Binary}, client.BuildAttachArgs("gated", true)...)
	var roCmd *exec.Cmd
	if runtime.GOOS == "linux" {
		quoted := make([]string, len(attachArgs))
		for i, a := range attachArgs {
			quoted[i] = "'" + strings.ReplaceAll(a, "'", "'\\''") + "'"
		}
		roCmd = exec.CommandContext(roCtx, "script", "-q", "-c", strings.Join(quoted, " "), "/dev/null")
	} else {
		roCmd = exec.CommandContext(roCtx, "script", append([]string{"-q", "/dev/null"}, attachArgs...)...)
	}
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMUX=") && !strings.HasPrefix(kv, "TMUX_PANE=") {
			env = append(env, kv)
		}
	}
	roCmd.Env = append(env, "TERM=xterm-256color")
	roStdin, err := roCmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer roStdin.Close()
	if err := roCmd.Start(); err != nil {
		t.Fatalf("start watcher failed: %v", err)
	}
	defer func() {
		roCancel()
		_ = roCmd.Wait()
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if wc, _ := client.WatcherCount(ctx, "gated"); wc >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if wc, err := client.WatcherCount(ctx, "gated"); err != nil || wc < 1 {
		t.Fatalf("expected watcher count >= 1, got %d (err=%v)", wc, err)
	}

	// 4. Verify list and capture report watchers >= 1, and exec/send/job_submit all succeed.
	listRes := callTool(6, "taimux_list", map[string]any{})
	var listItems []map[string]any
	if err := json.Unmarshal([]byte(listRes.Content[0].Text), &listItems); err != nil || len(listItems) != 1 || listItems[0]["watchers"] != float64(1) {
		t.Fatalf("expected list watchers=1, got %s", listRes.Content[0].Text)
	}
	capWatched := callTool(7, "taimux_capture", map[string]any{"name": "gated"})
	var capMap map[string]any
	if err := json.Unmarshal([]byte(capWatched.Content[0].Text), &capMap); err != nil || capMap["watchers"] != float64(1) {
		t.Fatalf("expected capture watchers=1, got %s", capWatched.Content[0].Text)
	}

	execRes := callTool(8, "taimux_exec", map[string]any{"name": "gated", "command": "echo WATCHED_EXEC_OK"})
	if execRes.IsError || !strings.Contains(execRes.Content[0].Text, "WATCHED_EXEC_OK") {
		t.Fatalf("expected watched exec to succeed, got %+v", execRes)
	}
	sendRes := callTool(9, "taimux_send", map[string]any{"name": "gated", "text": "echo WATCHED_SEND_OK", "enter": true, "wait_for": "WATCHED_SEND_OK"})
	if sendRes.IsError || !strings.Contains(sendRes.Content[0].Text, "WATCHED_SEND_OK") {
		t.Fatalf("expected watched send to succeed, got %+v", sendRes)
	}
	jobRes := callTool(10, "taimux_job_submit", map[string]any{"name": "gated", "command": "echo WATCHED_JOB_OK"})
	if jobRes.IsError || !strings.Contains(jobRes.Content[0].Text, `"job_id"`) {
		t.Fatalf("expected watched job_submit to succeed, got %+v", jobRes)
	}
	mouseRes := callTool(14, "taimux_mouse", map[string]any{"name": "gated", "action": "click", "col": 1, "row": 1})
	if mouseRes.IsError {
		t.Fatalf("expected watched mouse click to succeed, got %+v", mouseRes)
	}

	// 5. Detach watcher -> send is rejected again with no_watcher.
	roCancel()
	_ = roCmd.Wait()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if wc, _ := client.WatcherCount(ctx, "gated"); wc == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	assertNoWatcher(t, callTool(11, "taimux_send", map[string]any{"name": "gated", "text": "echo AFTER_DETACH", "enter": true}), "send after detach")
	assertNoWatcher(t, callTool(15, "taimux_mouse", map[string]any{"name": "gated", "action": "click", "col": 1, "row": 1}), "mouse after detach")
}
