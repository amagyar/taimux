package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
)

func TestCLIFormatValidationAndJSONErrors(t *testing.T) {
	// Unsupported --format is rejected across commands.
	for _, args := range [][]string{
		{"ls", "--format", "yaml"},
		{"version", "--format", "xml"},
		{"trust", "--list", "--format", "jsn"},
		{"doctor", "--format", "yaml"},
		{"start", "demo", "--format", "toml"},
		{"job", "status", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.0123456789abcdef0123456789abcdef", "--format", "yaml"},
	} {
		_, _, err := executeCLI(args...)
		if err == nil || !strings.Contains(err.Error(), "unsupported format") {
			t.Fatalf("args %v: expected unsupported format error, got %v", args, err)
		}
	}

	// Structured JSON errors emitted on stdout in --format json mode.
	for _, tc := range []struct {
		name     string
		args     []string
		wantCode string
	}{
		{"trust-conflict", []string{"trust", "--list", "--revoke", "--format", "json"}, "invalid_argument"},
		{"start-cmd-and-pos", []string{"start", "demo", "--cmd", "echo a", "--format", "json", "--", "echo", "b"}, "invalid_argument"},
		{"click-bad-col", []string{"click", "demo", "bad", "0", "--format", "json"}, "invalid_argument"},
		{"click-double-drag", []string{"click", "demo", "1", "1", "--double", "--drag-to", "2,2", "--format", "json"}, "invalid_argument"},
		{"scroll-bad-row", []string{"scroll", "demo", "0", "bad", "down", "--format", "json"}, "invalid_argument"},
		{"doctor-missing-tmux", []string{"--tmux-bin", "/nonexistent/taimux-no-tmux", "doctor", "--format", "json"}, "error"},
		{"job-status-missing", []string{"job", "status", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.0123456789abcdef0123456789abcdef", "--format", "json"}, "job_not_found"},
		{"job-cancel-missing", []string{"job", "cancel", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.0123456789abcdef0123456789abcdef", "--format", "json"}, "job_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, _, err := executeCLI(tc.args...)
			if err == nil {
				t.Fatalf("%s: expected error", tc.name)
			}
			var appErr app.Error
			if uErr := json.Unmarshal([]byte(stdout), &appErr); uErr != nil {
				t.Fatalf("%s: expected JSON error on stdout, got %q (unmarshal err: %v)", tc.name, stdout, uErr)
			}
			if appErr.Code != tc.wantCode {
				t.Fatalf("%s: expected error code %q, got %+v", tc.name, tc.wantCode, appErr)
			}
			if strings.Contains(stdout, `\u003c`) || strings.Contains(stdout, `\u003e`) {
				t.Fatalf("%s: expected HTML escaping disabled in CLI JSON, got %q", tc.name, stdout)
			}
		})
	}
}

func TestCLIExecTextTruncationMarker(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-exec-trunc-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _, _ = executeCLI("--socket", socket, "kill", "--all") })

	if _, stderr, err := executeCLI("--socket", socket, "start", "big", "--", "/bin/sh"); err != nil {
		t.Fatalf("start big failed: %v (%s)", err, stderr)
	}
	// Emit > 70 KiB so exec text mode exceeds DefaultReadLimit (64 KiB).
	out, stderr, err := executeCLI("--socket", socket, "exec", "big", `python3 -c 'print("A" * 72000)'`)
	if err != nil {
		t.Fatalf("exec big failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(out, "[taimux: output truncated; run 'taimux job output ") || !strings.Contains(out, "--offset ") {
		t.Fatalf("expected truncation marker with job_id and --offset in exec text output, got tail:\n%s", out[max(0, len(out)-300):])
	}
}
