package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/tmux"
)

func TestDoctorReportsLegacyProtection(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-doctor-legacy-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.KillAll(context.Background()) })
	if out, err := exec.Command(c.Binary, "-L", socket, "-f", "/dev/null", "new-session", "-d", "-s", "legacy", "/bin/sh").CombinedOutput(); err != nil {
		t.Fatalf("create legacy fixture: %v %s", err, out)
	}
	out, _, err := executeCLI("--socket", socket, "doctor", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var report DoctorReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Sessions) != 1 || report.Sessions[0].Protection != "legacy_unverified" {
		t.Fatalf("doctor falsely labels legacy protection: %+v", report)
	}
}

func TestCLIMixedPolicyNamespace(t *testing.T) {
	requireUnixSocketForCLI(t)
	work := t.TempDir()
	t.Chdir(work)
	if err := os.WriteFile(filepath.Join(work, ".taimux.yaml"), []byte("sandbox:\n  driver: auto\n  allow_network: false\n  writable_paths: [\".\"]\nrecording:\n  enabled: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, _, err := executeCLI("trust", work); err != nil {
		t.Fatalf("trust work dir: %v", err)
	}
	socket := fmt.Sprintf("taimux-cli-mixed-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	other, err := tmux.NewClient("", socket+"-other")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { c.KillAll(ctx); other.KillAll(ctx) })
	if _, err := other.Start(ctx, tmux.StartOptions{Name: "untouched", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	call := func(args ...string) string {
		t.Helper()
		out, stderr, err := executeCLI(append([]string{"--socket", socket}, args...)...)
		if err != nil {
			t.Fatalf("CLI %v: %v %s", args, err, stderr)
		}
		return out
	}
	for _, name := range []string{"open", "protected-a", "protected-b"} {
		dir := filepath.Join(work, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		protected := name != "open"
		out := call("start", name, "--sandbox="+fmt.Sprint(protected), "--record=false", "--workdir", dir, "--format", "json", "--", "/bin/sh")
		var info tmux.SessionInfo
		if err := json.Unmarshal([]byte(out), &info); err != nil {
			t.Fatal(err)
		}
		if (info.Protection == "protected") != protected {
			t.Fatalf("incorrect protection: %+v", info)
		}
		call("exec", name, "echo MARKER_"+name)
		out = call("capture", name, "--format", "json")
		if !strings.Contains(out, "MARKER_"+name) {
			t.Fatalf("capture reached wrong endpoint: %s", out)
		}
	}
	var list []tmux.SessionInfo
	if err := json.Unmarshal([]byte(call("ls", "--format", "json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("incomplete mixed session list: %+v", list)
	}
	call("kill", "protected-a")
	if !c.HasSession(ctx, "open") || !c.HasSession(ctx, "protected-b") {
		t.Fatal("per-name kill affected another endpoint")
	}
	call("kill", "--all")
	list, err = c.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("namespace cleanup incomplete: %+v %v", list, err)
	}
	if !other.HasSession(ctx, "untouched") {
		t.Fatal("namespace cleanup affected a different namespace")
	}
}

func TestCLIRequireWatcherFlag(t *testing.T) {
	requireUnixSocketForCLI(t)
	socket := fmt.Sprintf("taimux-cli-wgate-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { _ = c.KillAll(ctx) })

	if _, _, err := executeCLI("--socket", socket, "start", "gated", "--require-watcher", "--", "/bin/sh"); err != nil {
		t.Fatalf("start --require-watcher failed: %v", err)
	}
	_, stderr, err := executeCLI("--socket", socket, "exec", "gated", "echo hi")
	if err == nil {
		t.Fatalf("expected exec on unwatched --require-watcher session to fail")
	}
	combined := err.Error() + "\n" + stderr
	if !strings.Contains(combined, "no_watcher") && !strings.Contains(combined, "requires an active read-only human watcher") {
		t.Fatalf("expected no_watcher error, got: %s", combined)
	}
	for _, tc := range []struct {
		label string
		args  []string
	}{
		{"click", []string{"--socket", socket, "click", "gated", "1", "1"}},
		{"scroll", []string{"--socket", socket, "scroll", "gated", "1", "1", "down"}},
	} {
		_, stderr, err := executeCLI(tc.args...)
		if err == nil {
			t.Fatalf("expected %s on unwatched --require-watcher session to fail", tc.label)
		}
		combined := err.Error() + "\n" + stderr
		if !strings.Contains(combined, "no_watcher") && !strings.Contains(combined, "requires an active read-only human watcher") {
			t.Fatalf("expected no_watcher error for %s, got: %s", tc.label, combined)
		}
	}
}
