package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestDoctorReportsContainmentFieldsAndMixedModeJSON(t *testing.T) {
	// 1. Verify mixed-mode SessionInfo JSON clearly distinguishes native vs full.
	mixed := []tmux.SessionInfo{
		{
			Name:          "native-seatbelt",
			Cols:          80,
			Rows:          24,
			Protection:    "protected",
			ExecutionMode: "native",
			CleanupScope:  tmux.CleanupScopeOSSession,
		},
		{
			Name:          "full-container",
			Cols:          80,
			Rows:          24,
			Protection:    "protected",
			ExecutionMode: "full",
			CleanupScope:  tmux.CleanupScopeContainer,
		},
	}
	raw, err := json.Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded[0]["execution_mode"] != "native" || decoded[0]["cleanup_scope"] != "inherited_os_session" {
		t.Fatalf("native session metadata wrong: %+v", decoded[0])
	}
	if decoded[1]["execution_mode"] != "full" || decoded[1]["cleanup_scope"] != "dedicated_container" {
		t.Fatalf("full session metadata wrong: %+v", decoded[1])
	}

	// 2. Verify CLI start rejects --containment full without --sandbox.
	cmd := newRootCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--socket", "taimux-cli-containment-test", "start", "bad-full", "--containment", "full"})
	err = cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Fatalf("expected sandbox requirement error for --containment full without --sandbox, got %v", err)
	}

	// 3. Verify `taimux doctor --format json` exposes containment & full-support fields.
	docCmd := newRootCmd()
	stdout.Reset()
	stderr.Reset()
	docCmd.SetOut(&stdout)
	docCmd.SetErr(&stderr)
	docCmd.SetArgs([]string{"--socket", "taimux-cli-doctor-containment", "doctor", "--format", "json"})
	if err := docCmd.Execute(); err != nil {
		t.Fatalf("doctor --format json failed: %v", err)
	}
	var report DoctorReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal doctor JSON failed: %v\n%s", err, stdout.String())
	}
	if report.ContainmentMode != "native" {
		t.Fatalf("expected default containment_mode=native, got %q", report.ContainmentMode)
	}
	if report.NativeCleanupScope == "" || report.NativeCleanupScope == tmux.CleanupScopeContainer {
		t.Fatalf("native_cleanup_scope must not claim dedicated_container, got %q", report.NativeCleanupScope)
	}
	if report.FullContainmentCleanupScope != tmux.CleanupScopeContainer {
		t.Fatalf("expected full_containment_cleanup_scope=dedicated_container, got %q", report.FullContainmentCleanupScope)
	}
	if report.FullContainmentEngine == "" {
		t.Fatalf("expected full_containment_engine to be populated")
	}
}

func TestLiveCLIFullContainmentConformance(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	p, required := sandbox.ConformancePolicyFromEnv()
	adapter, _, err := sandbox.ResolveFullEngine(ctx, p, runtime.GOOS, sandbox.OSCommandRunner{}, sandbox.DefaultCapabilityMatrix)
	if err != nil {
		if required {
			t.Fatalf("required full-containment engine %q unavailable on %s: %v", p.Engine, runtime.GOOS, err)
		}
		t.Skipf("%s unavailable on %s: %v", p.Engine, runtime.GOOS, err)
	}
	p.Engine = adapter.Engine
	if _, err := sandbox.ResolveAndProbeImage(ctx, adapter, p.EffectiveImage(), nil); err != nil {
		if required {
			t.Fatalf("required conformance image %q unavailable on %s/%s: %v", p.EffectiveImage(), adapter.Engine, runtime.GOOS, err)
		}
		t.Skipf("image unavailable: %v", err)
	}

	workDir, err := os.MkdirTemp("/tmp", "tmx-cli-full-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })

	socket := fmt.Sprintf("taimux-cli-full-%d", time.Now().UnixNano())
	runCLI := func(args ...string) (string, string, error) {
		cmd := newRootCmd()
		var out, errBuf bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errBuf)
		cmd.SetArgs(append([]string{"--socket", socket}, args...))
		err := cmd.ExecuteContext(ctx)
		return out.String(), errBuf.String(), err
	}
	t.Cleanup(func() { _, _, _ = runCLI("kill", "--all") })

	// 1. Start full-containment session via CLI flags.
	startOut, startErr, err := runCLI("start", "clibox", "--sandbox", "--containment", "full", "--sandbox-engine", p.Engine, "--sandbox-image", p.EffectiveImage(), "--workdir", workDir, "--cols", "88", "--rows", "26", "--format", "json")
	if err != nil {
		t.Fatalf("CLI start full failed: %v (stderr=%s)", err, startErr)
	}
	var started tmux.SessionInfo
	if err := json.Unmarshal([]byte(startOut), &started); err != nil {
		t.Fatalf("unmarshal start JSON: %v\n%s", err, startOut)
	}
	if started.ExecutionMode != "full" || started.CleanupScope != tmux.CleanupScopeContainer || started.Cols != 88 || started.Rows != 26 {
		t.Fatalf("unexpected CLI start metadata: %+v", started)
	}

	// 2. Exec stateful command via CLI.
	execOut, execErr, err := runCLI("exec", "clibox", "echo CLI_FULL_OK", "--format", "json")
	if err != nil {
		t.Fatalf("CLI exec full failed: %v (stderr=%s)", err, execErr)
	}
	if !strings.Contains(execOut, "CLI_FULL_OK") {
		t.Fatalf("expected CLI_FULL_OK in exec output, got: %s", execOut)
	}

	// 3. List via CLI JSON reports execution_mode=full and cleanup_scope=dedicated_container.
	lsOut, _, err := runCLI("ls", "--format", "json")
	if err != nil {
		t.Fatalf("CLI ls failed: %v", err)
	}
	if !strings.Contains(lsOut, `"execution_mode": "full"`) || !strings.Contains(lsOut, `"cleanup_scope": "dedicated_container"`) {
		t.Fatalf("CLI ls JSON missing containment fields:\n%s", lsOut)
	}

	// 4. Kill via CLI.
	if _, killErr, err := runCLI("kill", "clibox"); err != nil {
		t.Fatalf("CLI kill failed: %v (stderr=%s)", err, killErr)
	}
}
