package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
	"github.com/amagyar/taimux/internal/version"
)

func requireUnixSocketForCLI(t *testing.T) {
	t.Helper()
	sockPath := filepath.Join("/tmp", fmt.Sprintf("taimux-cli-check-%d.sock", time.Now().UnixNano()))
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

func executeCLI(args ...string) (string, string, error) {
	cmd := newRootCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func TestVersionCommandAndFlag(t *testing.T) {
	flagOut, _, err := executeCLI("--version")
	if err != nil {
		t.Fatalf("--version failed: %v", err)
	}
	if !strings.Contains(flagOut, "taimux "+version.Version) {
		t.Fatalf("unexpected --version output: %q", flagOut)
	}

	jsonOut, _, err := executeCLI("version", "--format", "json")
	if err != nil {
		t.Fatalf("version --format json failed: %v", err)
	}
	var info version.BuildInfo
	if err := json.Unmarshal([]byte(jsonOut), &info); err != nil {
		t.Fatalf("unmarshal version json failed: %v (output=%q)", err, jsonOut)
	}
	if info.Version != version.Version || info.GoVersion == "" || info.OS == "" || info.Arch == "" {
		t.Fatalf("unexpected BuildInfo: %+v", info)
	}
}

func TestDoctorCommand(t *testing.T) {
	stdout, _, err := executeCLI("doctor", "--format", "json")
	if err != nil {
		t.Fatalf("doctor command failed: %v", err)
	}
	var report DoctorReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("failed to decode doctor json: %v (output=%q)", err, stdout)
	}
	if report.TmuxBinary == "" || !strings.Contains(report.TmuxVersion, "tmux") {
		t.Errorf("unexpected tmux report: %+v", report)
	}
	if !report.EmbeddedFallback {
		t.Errorf("expected EmbeddedFallback=true")
	}

	// Verify failure when tmux binary does not exist
	if _, _, err := executeCLI("doctor", "--tmux-bin", "/nonexistent/tmux"); err == nil {
		t.Fatalf("expected doctor to fail with nonexistent --tmux-bin")
	}
}

func TestCLISessionStartLsKill(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-cli-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	// 1. Start session
	stdout, stderr, err := executeCLI("--socket", socket, "start", "demo", "--cols", "110", "--rows", "28", "--", "/bin/sh")
	if err != nil {
		t.Fatalf("start failed: %v (stderr=%s)", err, stderr)
	}
	if !strings.Contains(stdout, `Started session "demo" (110x28)`) {
		t.Fatalf("unexpected start output: %q", stdout)
	}

	// 2. List sessions as JSON
	lsOut, _, err := executeCLI("--socket", socket, "ls", "--format", "json")
	if err != nil {
		t.Fatalf("ls failed: %v", err)
	}
	if !strings.Contains(lsOut, `"name": "demo"`) || !strings.Contains(lsOut, `"cols": 110`) {
		t.Fatalf("unexpected ls json output: %s", lsOut)
	}

	// 3. Kill session
	killOut, _, err := executeCLI("--socket", socket, "kill", "demo")
	if err != nil {
		t.Fatalf("kill failed: %v", err)
	}
	if !strings.Contains(killOut, `Killed session "demo"`) {
		t.Fatalf("unexpected kill output: %q", killOut)
	}
}

func TestCLIExecSendAndCaptureJSONAndText(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-cli-interact-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	if _, stderr, err := executeCLI("--socket", socket, "start", "ui", "--cols", "100", "--rows", "30", "--", "/bin/sh"); err != nil {
		t.Fatalf("start failed: %v (%s)", err, stderr)
	}

	// 1. Exec text output
	execOut, _, err := executeCLI("--socket", socket, "exec", "ui", "echo HELLO_CLI")
	if err != nil {
		t.Fatalf("exec failed: %v", err)
	}
	if strings.TrimSpace(execOut) != "HELLO_CLI" {
		t.Fatalf("expected HELLO_CLI, got %q", execOut)
	}

	// 2. Exec non-zero exit code returns ExitCodeError
	_, _, err = executeCLI("--socket", socket, "exec", "ui", "sh -c 'exit 17'")
	var exitErr *ExitCodeError
	if !errors.As(err, &exitErr) || exitErr.Code != 17 {
		t.Fatalf("expected ExitCodeError with code 17, got %v", err)
	}

	// 3. Send keys and wait for regex
	sendOut, _, err := executeCLI("--socket", socket, "send", "ui", "printf 'TUI_READY_LINE\\n'", "--enter", "--wait-for", "^TUI_READY_LINE", "--format", "text")
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if !strings.Contains(sendOut, "TUI_READY_LINE") {
		t.Fatalf("expected send text output to contain TUI_READY_LINE, got %q", sendOut)
	}

	// 4. Capture structured JSON output
	capOut, _, err := executeCLI("--socket", socket, "capture", "ui", "--format", "json")
	if err != nil {
		t.Fatalf("capture --format json failed: %v", err)
	}
	var capRes tmux.CaptureResult
	if err := json.Unmarshal([]byte(capOut), &capRes); err != nil {
		t.Fatalf("failed to unmarshal CaptureResult: %v (raw=%s)", err, capOut)
	}
	if capRes.Session != "ui" || capRes.Cols != 100 || capRes.Rows != 30 || !strings.Contains(capRes.Text, "TUI_READY_LINE") {
		t.Fatalf("unexpected CaptureResult: %+v", capRes)
	}
}

func TestCLIClickDragScrollAndOutOfBounds(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-cli-mouse-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	if _, stderr, err := executeCLI(
		"--socket", socket,
		"start", "ui",
		"--cols", "120", "--rows", "36",
		"--cmd", "stty -icanon -echo min 1 time 0; printf 'MOUSE_CLI_READY\\n'; cat -u -v",
	); err != nil {
		t.Fatalf("start failed: %v (%s)", err, stderr)
	}

	if _, stderr, err := executeCLI("--socket", socket, "capture", "ui", "--wait-for", "MOUSE_CLI_READY"); err != nil {
		t.Fatalf("wait for MOUSE_CLI_READY failed: %v (%s)", err, stderr)
	}

	// 1. Out-of-bounds coordinates rejected with descriptive error
	_, _, err := executeCLI("--socket", socket, "click", "ui", "150", "40")
	if err == nil || !strings.Contains(err.Error(), "(150, 40)") || !strings.Contains(err.Error(), "120x36") {
		t.Fatalf("expected out-of-bounds error for (150, 40) on 120x36, got: %v", err)
	}

	// 2. Click at (24, 8)
	clickOut, stderr, err := executeCLI(
		"--socket", socket,
		"click", "ui", "24", "8",
		"--wait-for", `\^\[\[<0;25;9M\^\[\[<0;25;9m`,
		"--format", "json",
	)
	if err != nil {
		t.Fatalf("click failed: %v (%s)", err, stderr)
	}
	var clickRes tmux.CaptureResult
	if err := json.Unmarshal([]byte(clickOut), &clickRes); err != nil {
		t.Fatalf("unmarshal click CaptureResult failed: %v", err)
	}
	if !strings.Contains(clickRes.Text, "^[[<0;25;9M^[[<0;25;9m") {
		t.Fatalf("expected click output to contain ^[[<0;25;9M^[[<0;25;9m, got:\n%s", clickRes.Text)
	}

	// 3. Drag from (10, 5) to (30, 5)
	dragOut, stderr, err := executeCLI(
		"--socket", socket,
		"click", "ui", "10", "5",
		"--drag-to", "30,5",
		"--wait-for", `\^\[\[<32;31;6M\^\[\[<0;31;6m`,
	)
	if err != nil {
		t.Fatalf("drag failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(dragOut, "^[[<32;31;6M^[[<0;31;6m") {
		t.Fatalf("expected drag output to contain ^[[<32;31;6M^[[<0;31;6m, got:\n%s", dragOut)
	}

	// 4. Scroll down 2 lines at (15, 10)
	scrollOut, stderr, err := executeCLI(
		"--socket", socket,
		"scroll", "ui", "15", "10", "down",
		"--lines", "2",
		"--wait-for", `\^\[\[<65;16;11M\^\[\[<65;16;11M`,
	)
	if err != nil {
		t.Fatalf("scroll failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(scrollOut, "^[[<65;16;11M^[[<65;16;11M") {
		t.Fatalf("expected scroll output to contain ^[[<65;16;11M^[[<65;16;11M, got:\n%s", scrollOut)
	}
}

func TestCLIMCPStdio(t *testing.T) {
	cmd := newRootCmd()
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	cmd.SetIn(strings.NewReader(input))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"mcp"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("taimux mcp failed: %v (stderr=%s)", err, stderr.String())
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC responses from taimux mcp, got %d:\n%s", len(lines), stdout.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2024-11-05"`) {
		t.Errorf("unexpected initialize response: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"taimux_capture"`) || !strings.Contains(lines[1], `"taimux_exec"`) {
		t.Errorf("unexpected tools/list response: %s", lines[1])
	}
}

func TestEndToEndAgentWorkflowWithScreenshotAndRuler(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-e2e-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	// 1. Start session
	if _, stderr, err := executeCLI("--socket", socket, "start", "e2e", "--cols", "120", "--rows", "36", "--", "/bin/sh"); err != nil {
		t.Fatalf("start failed: %v (%s)", err, stderr)
	}

	// 2. Exec stateful commands
	if _, stderr, err := executeCLI("--socket", socket, "exec", "e2e", "export AGENT_STAGE=running && cd /tmp"); err != nil {
		t.Fatalf("exec 1 failed: %v (%s)", err, stderr)
	}
	execOut, stderr, err := executeCLI("--socket", socket, "exec", "e2e", "echo $AGENT_STAGE", "--format", "json")
	if err != nil {
		t.Fatalf("exec 2 failed: %v (%s)", err, stderr)
	}
	var execRes tmux.ExecResult
	if err := json.Unmarshal([]byte(execOut), &execRes); err != nil {
		t.Fatalf("unmarshal ExecResult failed: %v", err)
	}
	if execRes.ExitCode != 0 || strings.TrimSpace(execRes.Output) != "running" {
		t.Fatalf("unexpected ExecResult: %+v", execRes)
	}

	// 3. Render interactive TUI frame via send + --settle
	tuiCmd := `printf '\033[1;32m┌────────────────────┐\033[0m\n│ \ue0b0 E2E_TUI_VIEW \uf07b  │\n└────────────────────┘\n'`
	if _, stderr, err := executeCLI("--socket", socket, "send", "e2e", tuiCmd, "--enter", "--settle", "200ms"); err != nil {
		t.Fatalf("send failed: %v (%s)", err, stderr)
	}

	// 4. Capture with --screenshot and --ruler
	shotPath := filepath.Join(t.TempDir(), "e2e-ruler.png")
	capOut, stderr, err := executeCLI("--socket", socket, "capture", "e2e", "--screenshot", shotPath, "--ruler", "--format", "json")
	if err != nil {
		t.Fatalf("capture failed: %v (%s)", err, stderr)
	}
	var capRes tmux.CaptureResult
	if err := json.Unmarshal([]byte(capOut), &capRes); err != nil {
		t.Fatalf("unmarshal CaptureResult failed: %v", err)
	}
	if !strings.Contains(capRes.Text, "E2E_TUI_VIEW") {
		t.Fatalf("expected capture text to contain E2E_TUI_VIEW, got:\n%s", capRes.Text)
	}
	if capRes.ScreenshotPath != shotPath {
		t.Fatalf("expected screenshot_path=%q, got %q", shotPath, capRes.ScreenshotPath)
	}
	pngData, err := os.ReadFile(shotPath)
	if err != nil {
		t.Fatalf("failed to read screenshot file: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatalf("failed to decode screenshot PNG: %v", err)
	}
	if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		t.Fatalf("unexpected image bounds: %v", img.Bounds())
	}

	// 5. Kill session and verify zero remaining sessions
	if _, stderr, err := executeCLI("--socket", socket, "kill", "e2e"); err != nil {
		t.Fatalf("kill failed: %v (%s)", err, stderr)
	}
	lsOut, _, err := executeCLI("--socket", socket, "ls", "--format", "json")
	if err != nil {
		t.Fatalf("ls after kill failed: %v", err)
	}
	if strings.TrimSpace(lsOut) != "[]" {
		t.Fatalf("expected 0 remaining sessions on socket %s, got: %s", socket, lsOut)
	}
	_, _, _ = executeCLI("--socket", socket, "kill", "--all")
}

func TestCLIFlightRecorderStartExecSendAndDifferentialFrames(t *testing.T) {
	requireUnixSocketForCLI(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	recBaseDir := t.TempDir()
	socket := fmt.Sprintf("taimux-rec-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})
	if _, stderr, err := executeCLI(
		"--socket", socket,
		"start", "rec-dev",
		"--cols", "100", "--rows", "30",
		"--record", "--record-dir", recBaseDir,
		"--", "/bin/sh",
	); err != nil {
		t.Fatalf("start --record failed: %v (%s)", err, stderr)
	}

	// Run a multi-step command via send that updates the screen twice separated by 250ms
	if _, stderr, err := executeCLI(
		"--socket", socket,
		"send", "rec-dev",
		"printf 'STEP_A\\n'; sleep 0.25; printf 'STEP_B\\n'",
		"--enter",
		"--wait-for", "^STEP_B",
	); err != nil {
		t.Fatalf("send failed: %v (%s)", err, stderr)
	}

	// Run an exec command
	if _, stderr, err := executeCLI("--socket", socket, "exec", "rec-dev", "echo EXEC_RECORDED"); err != nil {
		t.Fatalf("exec failed: %v (%s)", err, stderr)
	}

	rec, err := recorder.FindSession(recBaseDir, "rec-dev")
	if err != nil {
		t.Fatalf("FindSession failed: %v", err)
	}
	events, err := rec.ReadEvents()
	if err != nil {
		t.Fatalf("ReadEvents failed: %v", err)
	}
	if len(events) < 3 {
		t.Fatalf("expected at least 3 recorded events (start, send/frame, exec), got %d: %+v", len(events), events)
	}

	var hasStart, hasSend, hasExec bool
	var prevElapsed int64
	for i, ev := range events {
		if i > 0 && ev.ElapsedMs < prevElapsed {
			t.Fatalf("non-monotonic elapsed_ms at index %d: %d < %d", i, ev.ElapsedMs, prevElapsed)
		}
		prevElapsed = ev.ElapsedMs
		switch ev.Type {
		case "start":
			hasStart = true
		case "send":
			hasSend = true
		case "exec":
			hasExec = true
		}
	}
	if !hasStart || !hasSend || !hasExec {
		t.Fatalf("missing expected event types (start=%v, send=%v, exec=%v): %+v", hasStart, hasSend, hasExec, events)
	}

	// Verify `taimux log <name> --format json`
	logJSON, stderr, err := executeCLI("--socket", socket, "log", "rec-dev", "--format", "json")
	if err != nil {
		t.Fatalf("log --format json failed: %v (%s)", err, stderr)
	}
	var loggedEvents []recorder.Event
	if err := json.Unmarshal([]byte(logJSON), &loggedEvents); err != nil {
		t.Fatalf("unmarshal log json failed: %v (raw=%s)", err, logJSON)
	}
	if len(loggedEvents) < 3 || loggedEvents[0].FramePath == "" {
		t.Fatalf("unexpected loggedEvents: %+v", loggedEvents)
	}

	// Verify `taimux replay <name> --html <path>` works even after session is killed
	if _, stderr, err := executeCLI("--socket", socket, "kill", "rec-dev"); err != nil {
		t.Fatalf("kill rec-dev failed: %v (%s)", err, stderr)
	}
	htmlOut := filepath.Join(t.TempDir(), "rec-dev-replay.html")
	replayOut, stderr, err := executeCLI(
		"--socket", socket,
		"replay", "rec-dev",
		"--record-dir", recBaseDir,
		"--html", htmlOut,
	)
	if err != nil {
		t.Fatalf("replay --html failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(replayOut, htmlOut) {
		t.Fatalf("expected replay output to mention %s, got: %s", htmlOut, replayOut)
	}
	htmlContent, err := os.ReadFile(htmlOut)
	if err != nil {
		t.Fatalf("failed to read generated HTML replay: %v", err)
	}
	if !strings.Contains(string(htmlContent), "EXEC_RECORDED") || !strings.Contains(string(htmlContent), "data:image/png;base64,") {
		t.Fatalf("expected HTML replay to contain recorded command summary and base64 PNG frames")
	}
}

func TestCLIWaitStylesScrollbackRegionScaleAndScreenshotPath(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-cli-erg-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	recBaseDir := t.TempDir()
	if _, stderr, err := executeCLI(
		"--socket", socket,
		"start", "erg",
		"--cols", "80", "--rows", "12",
		"--record", "--record-dir", recBaseDir,
		"--", "/bin/sh",
	); err != nil {
		t.Fatalf("start failed: %v (%s)", err, stderr)
	}

	// 1. Test `taimux wait erg --for 100ms` and verify it logs a "wait" event in events.jsonl
	if _, stderr, err := executeCLI("--socket", socket, "wait", "erg", "--for", "100ms"); err != nil {
		t.Fatalf("wait --for 100ms failed: %v (%s)", err, stderr)
	}
	rec, err := recorder.FindSession(recBaseDir, "erg")
	if err != nil {
		t.Fatalf("FindSession failed: %v", err)
	}
	events, _ := rec.ReadEvents()
	foundWait := false
	for _, ev := range events {
		if ev.Type == "wait" {
			foundWait = true
			break
		}
	}
	if !foundWait {
		t.Fatalf("expected 'wait' event in events.jsonl, got: %+v", events)
	}

	// 2. Test `--styles` and `--screenshot` path reporting in text mode with `--region` and `--scale`
	if _, stderr, err := executeCLI("--socket", socket, "send", "erg", `printf '\033[1;31mRED_ALERT\033[0m\n'`, "--enter", "--wait-for", "RED_ALERT"); err != nil {
		t.Fatalf("send RED_ALERT failed: %v (%s)", err, stderr)
	}

	shotPath := filepath.Join(t.TempDir(), "cropped.png")
	capText, stderr, err := executeCLI(
		"--socket", socket,
		"capture", "erg",
		"--styles",
		"--screenshot", shotPath,
		"--region", "0,0,20,6",
		"--scale", "2",
	)
	if err != nil {
		t.Fatalf("capture with styles/region/scale failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(capText, "[styles]") || !strings.Contains(capText, "RED_ALERT") {
		t.Fatalf("expected text output to include [styles] section with RED_ALERT, got:\n%s", capText)
	}
	if !strings.Contains(capText, "[screenshot: "+shotPath) {
		t.Fatalf("expected text output to report saved screenshot path %s, got:\n%s", shotPath, capText)
	}
}

func TestCLIKeepAndSessionEndedVisibility(t *testing.T) {
	socket := fmt.Sprintf("taimux-cli-keep-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	if _, stderr, err := executeCLI(
		"--socket", socket,
		"start", "deadcli",
		"--keep",
		"--cols", "80", "--rows", "12",
		"--cmd", "echo CLI_BOOM; exit 7",
	); err != nil {
		t.Fatalf("start --keep failed: %v (%s)", err, stderr)
	}

	// Wait until ls --format json reports pane_dead: true.
	var lsJSON string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		out, _, err := executeCLI("--socket", socket, "ls", "--format", "json")
		if err != nil {
			t.Fatalf("ls --format json failed: %v", err)
		}
		if strings.Contains(out, `"pane_dead": true`) {
			lsJSON = out
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(lsJSON, `"pane_dead": true`) || !strings.Contains(lsJSON, `"exit_code": 7`) {
		t.Fatalf("expected ls JSON to contain pane_dead and exit_code 7, got:\n%s", lsJSON)
	}

	lsText, _, err := executeCLI("--socket", socket, "ls")
	if err != nil {
		t.Fatalf("ls text failed: %v", err)
	}
	if !strings.Contains(lsText, "exited (7)") {
		t.Fatalf("expected ls text to show 'exited (7)', got:\n%s", lsText)
	}

	capText, _, err := executeCLI("--socket", socket, "capture", "deadcli")
	if err != nil {
		t.Fatalf("capture text on dead --keep session failed: %v", err)
	}
	if !strings.Contains(capText, "CLI_BOOM") || !strings.Contains(capText, `[session "deadcli" ended (exit 7)]`) {
		t.Fatalf("expected capture text to include CLI_BOOM and ended notice, got:\n%s", capText)
	}

	capJSON, _, err := executeCLI("--socket", socket, "capture", "deadcli", "--format", "json")
	if err != nil {
		t.Fatalf("capture json on dead --keep session failed: %v", err)
	}
	if !strings.Contains(capJSON, `"pane_dead": true`) || !strings.Contains(capJSON, `"exit_code": 7`) {
		t.Fatalf("expected capture JSON to include pane_dead and exit_code 7, got:\n%s", capJSON)
	}

	sendOut, _, sendErr := executeCLI("--socket", socket, "send", "deadcli", "--text", "hi", "--enter", "--format", "json")
	if sendErr == nil {
		t.Fatalf("expected send on dead pane to fail")
	}
	if !strings.Contains(sendOut, `"code":"session_ended"`) || !strings.Contains(sendOut, `exit 7`) {
		t.Fatalf("expected JSON session_ended error from send, got stdout=%q err=%v", sendOut, sendErr)
	}
}

func TestCLIEnterDelayAndWaitForGone(t *testing.T) {
	socket := fmt.Sprintf("taimux-cli-ed-wfg-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	if _, stderr, err := executeCLI("--socket", socket, "start", "tui", "--cols", "80", "--rows", "12", "--", "/bin/sh"); err != nil {
		t.Fatalf("start failed: %v (%s)", err, stderr)
	}

	// Negative --enter-delay fails validation before side effects.
	if _, _, err := executeCLI("--socket", socket, "send", "tui", "--text", "echo NOPE", "--enter", "--enter-delay", "-5ms"); err == nil {
		t.Fatalf("expected negative --enter-delay to fail")
	}

	start := time.Now()
	out, stderr, err := executeCLI(
		"--socket", socket,
		"send", "tui",
		"--text", `printf '\033[2J\033[HWorking...\n'; sleep 0.8; printf '\033[2J\033[HCLI_DONE\n'`,
		"--enter",
		"--enter-delay", "150ms",
		"--wait-for", `Working\.\.\.`,
		"--timeout", "5s",
	)
	if err != nil {
		t.Fatalf("send with --enter-delay failed: %v (%s)", err, stderr)
	}
	if time.Since(start) < 130*time.Millisecond {
		t.Fatalf("expected --enter-delay 150ms to delay >= 130ms")
	}
	if !strings.Contains(out, "Working...") {
		t.Fatalf("expected Working... in send output, got:\n%s", out)
	}

	waitOut, stderr, err := executeCLI("--socket", socket, "wait", "tui", "--wait-for-gone", `Working\.\.\.`, "--settle", "100ms", "--timeout", "5s")
	if err != nil {
		t.Fatalf("wait --wait-for-gone failed: %v (%s)", err, stderr)
	}
	if strings.Contains(waitOut, "Working...") || !strings.Contains(waitOut, "CLI_DONE") {
		t.Fatalf("unexpected wait --wait-for-gone output:\n%s", waitOut)
	}
}

func TestCLICaptureTrimAndTextRegion(t *testing.T) {
	socket := fmt.Sprintf("taimux-cli-trim-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	if _, stderr, err := executeCLI("--socket", socket, "start", "box", "--cols", "80", "--rows", "12", "--", "/bin/sh"); err != nil {
		t.Fatalf("start failed: %v (%s)", err, stderr)
	}

	// Render a boxed screen with a right-hand side panel starting at col 40.
	script := `printf '\033[2J\033[H┌──────────────────────────┐            │ SIDE_HDR\n│                          │            │ SIDE_1\n│  MAIN_CONTENT_LINE       │            │ SIDE_2\n└──────────────────────────┘            │ SIDE_3\n'`
	if _, stderr, err := executeCLI("--socket", socket, "send", "box", "--text", script, "--enter", "--wait-for", "MAIN_CONTENT_LINE"); err != nil {
		t.Fatalf("send box failed: %v (%s)", err, stderr)
	}

	// 1. Capture with --region (no --screenshot) + --trim drops side panel, borders, and blank rows.
	out, stderr, err := executeCLI("--socket", socket, "capture", "box", "--region", "0,0,35,6", "--trim")
	if err != nil {
		t.Fatalf("capture --region --trim failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(out, "MAIN_CONTENT_LINE") {
		t.Fatalf("expected MAIN_CONTENT_LINE in trimmed region capture, got:\n%s", out)
	}
	if strings.Contains(out, "SIDE_HDR") || strings.Contains(out, "SIDE_1") {
		t.Fatalf("expected right side panel to be cropped out, got:\n%s", out)
	}
	if strings.Contains(out, "┌──") || strings.Contains(out, "└──") {
		t.Fatalf("expected border-only lines to be trimmed, got:\n%s", out)
	}

	// 2. Out-of-bounds --region rejected.
	if _, _, err := executeCLI("--socket", socket, "capture", "box", "--region", "60,0,40,6"); err == nil {
		t.Fatalf("expected out-of-bounds --region to fail")
	}
}

func TestCLIClickMatch(t *testing.T) {
	socket := fmt.Sprintf("taimux-cli-click-match-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	if _, stderr, err := executeCLI(
		"--socket", socket,
		"start", "clickui",
		"--cols", "80", "--rows", "12",
		"--cmd", "stty -icanon -echo min 1 time 0; printf 'Header\\n    Ask anything...\\n'; cat -u -v",
	); err != nil {
		t.Fatalf("start failed: %v (%s)", err, stderr)
	}
	if _, _, err := executeCLI("--socket", socket, "capture", "clickui", "--wait-for", `Ask anything\.\.\.`, "--timeout", "3s"); err != nil {
		t.Fatalf("wait for prompt failed: %v", err)
	}

	// Conflicting positional coords + --match rejected.
	if _, _, err := executeCLI("--socket", socket, "click", "clickui", "1", "1", "--match", "Ask"); err == nil {
		t.Fatalf("expected error when combining positional coords and --match")
	}

	// Unmatched regex rejected.
	if _, _, err := executeCLI("--socket", socket, "click", "clickui", "--match", "DOES_NOT_EXIST"); err == nil {
		t.Fatalf("expected error for unmatched --match")
	}

	// "    Ask anything..." is at 0-based (4, 1) -> with --offset 1,0 -> (5, 1) -> 1-based SGR (6, 2).
	out, stderr, err := executeCLI(
		"--socket", socket,
		"click", "clickui",
		"--match", `Ask anything\.\.\.`,
		"--offset", "1,0",
		"--wait-for", `\^\[\[<0;6;2M\^\[\[<0;6;2m`,
		"--timeout", "3s",
	)
	if err != nil {
		t.Fatalf("click --match failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(out, "^[[<0;6;2M^[[<0;6;2m") {
		t.Fatalf("expected SGR click at (6,2), got:\n%s", out)
	}
}

func TestCLIResizeAndSendHelpKeyGrammar(t *testing.T) {
	// 1. send --help documents tmux named-key grammar.
	helpOut, _, err := executeCLI("send", "--help")
	if err != nil {
		t.Fatalf("send --help failed: %v", err)
	}
	for _, token := range []string{"Enter", "Escape", "Tab", "C-c", "Up", "Down", "M-x"} {
		if !strings.Contains(helpOut, token) {
			t.Fatalf("expected send --help to document %q, got:\n%s", token, helpOut)
		}
	}

	// 2. taimux resize updates geometry and records a "resize" event.
	socket := fmt.Sprintf("taimux-cli-resize-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})
	recDir := t.TempDir()
	if _, stderr, err := executeCLI(
		"--socket", socket,
		"start", "rsz",
		"--cols", "100", "--rows", "30",
		"--record", "--record-dir", recDir,
		"--", "/bin/sh",
	); err != nil {
		t.Fatalf("start failed: %v (%s)", err, stderr)
	}

	if _, _, err := executeCLI("--socket", socket, "resize", "rsz", "--cols", "0", "--rows", "24"); err == nil {
		t.Fatalf("expected invalid --cols 0 to fail")
	}

	resizeOut, stderr, err := executeCLI("--socket", socket, "resize", "rsz", "--cols", "80", "--rows", "24", "--format", "json")
	if err != nil {
		t.Fatalf("resize failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(resizeOut, `"cols": 80`) || !strings.Contains(resizeOut, `"rows": 24`) {
		t.Fatalf("unexpected resize JSON output:\n%s", resizeOut)
	}

	capOut, stderr, err := executeCLI("--socket", socket, "capture", "rsz", "--format", "json")
	if err != nil {
		t.Fatalf("capture after resize failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(capOut, `"cols": 80`) || !strings.Contains(capOut, `"rows": 24`) {
		t.Fatalf("expected capture after resize to report 80x24, got:\n%s", capOut)
	}

	logOut, stderr, err := executeCLI("--socket", socket, "log", "rsz", "--record-dir", recDir)
	if err != nil {
		t.Fatalf("log after resize failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(logOut, "resize") {
		t.Fatalf("expected 'resize' event in log output, got:\n%s", logOut)
	}
}

func TestCLITrustAndUntrustedConfigNotice(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, ".taimux.yaml"), []byte("viewport:\n  cols: 142\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(projDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	socket := fmt.Sprintf("taimux-trust-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _, _ = executeCLI("--socket", socket, "kill", "--all") })

	// 1. Untrusted project config is ignored with a stderr notice.
	_, stderr, err := executeCLI("--socket", socket, "ls")
	if err != nil {
		t.Fatalf("ls in untrusted dir failed: %v", err)
	}
	if !strings.Contains(stderr, "ignoring untrusted project config") || !strings.Contains(stderr, "taimux trust") {
		t.Fatalf("expected untrusted config stderr notice, got: %q", stderr)
	}

	// 2. Trusting the directory allows project config and suppresses the notice.
	trustOut, _, err := executeCLI("trust", ".")
	if err != nil || !strings.Contains(trustOut, "Trusted directory") {
		t.Fatalf("taimux trust failed: out=%q err=%v", trustOut, err)
	}
	listOut, _, err := executeCLI("trust", "--list")
	if err != nil || strings.TrimSpace(listOut) == "" {
		t.Fatalf("taimux trust --list failed: out=%q err=%v", listOut, err)
	}

	startOut, startErr, err := executeCLI("--socket", socket, "start", "trustedapp", "--format", "json", "--", "/bin/sh")
	if err != nil {
		t.Fatalf("start in trusted dir failed: %v (%s)", err, startErr)
	}
	if strings.Contains(startErr, "ignoring untrusted") {
		t.Fatalf("unexpected untrusted notice after trust: %q", startErr)
	}
	if !strings.Contains(startOut, `"cols": 142`) {
		t.Fatalf("expected trusted .taimux.yaml cols=142, got:\n%s", startOut)
	}

	// 3. Revoking trust restores untrusted behavior.
	revOut, _, err := executeCLI("trust", "--revoke", ".")
	if err != nil || !strings.Contains(revOut, "Revoked trust") {
		t.Fatalf("taimux trust --revoke failed: out=%q err=%v", revOut, err)
	}
	_, stderrAfter, err := executeCLI("--socket", socket, "ls")
	if err != nil {
		t.Fatalf("ls after revoke failed: %v", err)
	}
	if !strings.Contains(stderrAfter, "ignoring untrusted project config") {
		t.Fatalf("expected untrusted notice after revoke, got: %q", stderrAfter)
	}
}

func TestCLIDoctorAndStartEffectivePolicyOutput(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, ".taimux.yaml"), []byte("viewport:\n  cols: 110\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(projDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	socket := fmt.Sprintf("taimux-doc-pol-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _, _ = executeCLI("--socket", socket, "kill", "--all") })

	// 1. doctor text and JSON report config provenance, trust status, and effective sandbox/MCP policy.
	docText, _, err := executeCLI("--socket", socket, "doctor")
	if err != nil {
		t.Fatalf("doctor text failed: %v", err)
	}
	for _, want := range []string{"global config:", "project config:", "ignored (untrusted)", "effective sandbox:", "mcp policy:", "require_watcher=", "font chain:"} {
		if !strings.Contains(docText, want) {
			t.Fatalf("expected doctor text to include %q, got:\n%s", want, docText)
		}
	}

	docJSON, _, err := executeCLI("--socket", socket, "doctor", "--format", "json")
	if err != nil {
		t.Fatalf("doctor json failed: %v", err)
	}
	var rawDoctor map[string]any
	if err := json.Unmarshal([]byte(docJSON), &rawDoctor); err != nil {
		t.Fatalf("unmarshal raw doctor JSON: %v", err)
	}
	if sb, ok := rawDoctor["effective_sandbox"].(map[string]any); !ok {
		t.Fatalf("expected effective_sandbox object in doctor JSON")
	} else {
		if _, hasSnake := sb["allow_network"]; !hasSnake {
			t.Fatalf("expected snake_case effective_sandbox keys, got %v", sb)
		}
		if _, hasPascal := sb["AllowNetwork"]; hasPascal {
			t.Fatalf("unexpected PascalCase key in effective_sandbox: %v", sb)
		}
	}
	if _, ok := rawDoctor["discovered_fonts"].([]any); !ok {
		t.Fatalf("expected discovered_fonts to serialize as JSON array (not null), got %#v", rawDoctor["discovered_fonts"])
	}
	var report DoctorReport
	if err := json.Unmarshal([]byte(docJSON), &report); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v", err)
	}
	if !report.ConfigProvenance.ProjectIgnored || report.ConfigProvenance.ProjectTrusted {
		t.Fatalf("expected untrusted project provenance in doctor JSON, got %+v", report.ConfigProvenance)
	}
	if report.EffectiveMCP.AllowImageOverride || report.EffectiveMCP.AllowKillAll {
		t.Fatalf("expected MCP policy ceiling false by default, got %+v", report.EffectiveMCP)
	}

	// 2. start text output includes protection and mode.
	startOut, _, err := executeCLI("--socket", socket, "start", "polapp", "--", "/bin/sh")
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if !strings.Contains(startOut, "protection=unrestricted") || !strings.Contains(startOut, "mode=native") {
		t.Fatalf("expected protection and mode in start text output, got: %q", startOut)
	}
}
