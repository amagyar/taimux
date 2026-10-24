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

	"github.com/adev/taimux/internal/tmux"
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
