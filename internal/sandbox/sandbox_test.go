package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResolveAutoDriverByOS(t *testing.T) {
	darwinDrv, err := ResolveDriver("auto", "darwin")
	if err != nil || darwinDrv.Name() != "seatbelt" {
		t.Fatalf("expected seatbelt on darwin, got %v (err=%v)", darwinDrv, err)
	}

	linuxDrv, err := ResolveDriver("auto", "linux")
	if err != nil || linuxDrv.Name() != "bwrap" {
		t.Fatalf("expected bwrap on linux, got %v (err=%v)", linuxDrv, err)
	}
}

func TestSeatbeltWrapCommandAndProfile(t *testing.T) {
	workDir := "/Users/example/project"
	policy := Policy{
		Enabled:       true,
		Driver:        "seatbelt",
		AllowNetwork:  false,
		WritablePaths: []string{".", "/tmp"},
		WorkDir:       workDir,
	}

	drv := &SeatbeltDriver{}
	wrapped, err := drv.WrapCommand([]string{"/bin/zsh", "-l"}, policy)
	if err != nil {
		t.Fatalf("WrapCommand failed: %v", err)
	}
	if len(wrapped) != 5 || wrapped[0] != "sandbox-exec" || wrapped[1] != "-p" || wrapped[3] != "/bin/zsh" {
		t.Fatalf("unexpected wrapped command: %v", wrapped)
	}
	profile := wrapped[2]
	if !strings.Contains(profile, "(deny file-write*)") {
		t.Errorf("expected deny file-write* in profile:\n%s", profile)
	}
	if !strings.Contains(profile, `(subpath "/Users/example/project")`) {
		t.Errorf("expected project path in profile:\n%s", profile)
	}
	if !strings.Contains(profile, `(subpath "/tmp")`) {
		t.Errorf("expected /tmp in profile:\n%s", profile)
	}
	if !strings.Contains(profile, "(deny network*)") {
		t.Errorf("expected deny network* when AllowNetwork=false:\n%s", profile)
	}
}

func TestBwrapWrapCommand(t *testing.T) {
	workDir := "/home/user/repo"
	policy := Policy{
		Enabled:       true,
		Driver:        "bwrap",
		AllowNetwork:  false,
		WritablePaths: []string{".", "/tmp"},
		WorkDir:       workDir,
	}

	drv := &BwrapDriver{}
	wrapped, err := drv.WrapCommand([]string{"/bin/bash"}, policy)
	if err != nil {
		t.Fatalf("WrapCommand failed: %v", err)
	}
	joined := strings.Join(wrapped, " ")
	for _, want := range []string{
		"bwrap --ro-bind / / --dev /dev --proc /proc",
		"--bind /home/user/repo /home/user/repo",
		"--bind /tmp /tmp",
		"--unshare-net",
		"--chdir /home/user/repo -- /bin/bash",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected %q in wrapped command %q", want, joined)
		}
	}
}

func TestDockerAndCustomDrivers(t *testing.T) {
	workDir := "/workspace/app"
	dockerPolicy := Policy{
		Enabled:       true,
		Driver:        "docker",
		AllowNetwork:  false,
		WritablePaths: []string{"."},
		WorkDir:       workDir,
		DockerImage:   "ubuntu:24.04",
	}
	dockerWrapped, err := Wrap([]string{"sh", "-c", "echo hi"}, dockerPolicy)
	if err != nil {
		t.Fatalf("Docker Wrap failed: %v", err)
	}
	joined := strings.Join(dockerWrapped, " ")
	if !strings.Contains(joined, "docker run --rm -i --network none -v /workspace/app:/workspace/app:rw -w /workspace/app ubuntu:24.04 sh -c echo hi") {
		t.Errorf("unexpected docker command: %s", joined)
	}

	customPolicy := Policy{
		Enabled:       true,
		Driver:        "custom",
		CustomCommand: []string{"my-sandbox", "--strict", "--"},
	}
	customWrapped, err := Wrap([]string{"zsh"}, customPolicy)
	if err != nil {
		t.Fatalf("Custom Wrap failed: %v", err)
	}
	if strings.Join(customWrapped, " ") != "my-sandbox --strict -- zsh" {
		t.Errorf("unexpected custom wrapped command: %v", customWrapped)
	}
}

func TestOSConditionalSandboxExecution(t *testing.T) {
	allowedDir := t.TempDir()
	forbiddenDir := t.TempDir()

	policy := Policy{
		Enabled:       true,
		Driver:        "auto",
		AllowNetwork:  true,
		WritablePaths: []string{allowedDir},
		WorkDir:       allowedDir,
	}

	drv, err := ResolveDriver("auto", runtime.GOOS)
	if err != nil || !drv.Available() {
		t.Skipf("sandbox driver for %s not available: %v", runtime.GOOS, err)
	}

	// Probe whether the test process itself is already running inside a non-nestable OS sandbox.
	probeCmd, err := drv.WrapCommand([]string{"/bin/sh", "-c", "true"}, policy)
	if err != nil {
		t.Fatalf("failed to wrap probe command: %v", err)
	}
	if out, err := exec.Command(probeCmd[0], probeCmd[1:]...).CombinedOutput(); err != nil {
		t.Skipf("skipping live nested sandbox execution inside outer sandbox (%v: %s)", err, strings.TrimSpace(string(out)))
	}

	// 1. Write inside allowedDir must succeed
	allowedFile := filepath.Join(allowedDir, "ok.txt")
	allowCmd, err := drv.WrapCommand([]string{"/bin/sh", "-c", "touch " + allowedFile}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(allowCmd[0], allowCmd[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("expected write inside allowed writable_path to succeed, got %v: %s", err, string(out))
	}
	if _, err := os.Stat(allowedFile); err != nil {
		t.Fatalf("expected %s to exist: %v", allowedFile, err)
	}

	// 2. Write inside forbiddenDir must fail with permission denied
	forbiddenFile := filepath.Join(forbiddenDir, "unauthorized.txt")
	denyCmd, err := drv.WrapCommand([]string{"/bin/sh", "-c", "touch " + forbiddenFile}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(denyCmd[0], denyCmd[1:]...).CombinedOutput(); err == nil {
		t.Fatalf("expected write outside writable_paths to fail, but succeeded (output: %s)", string(out))
	}
}

func TestPolicyContainmentValidation(t *testing.T) {
	// Native is default and valid with sandboxing disabled.
	p := Policy{}
	if p.EffectiveContainment() != ContainmentNative {
		t.Fatalf("expected native default, got %q", p.EffectiveContainment())
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("expected default native policy to be valid, got %v", err)
	}

	// Full containment with sandboxing disabled must fail.
	fullDisabled := Policy{Enabled: false, Containment: ContainmentFull}
	if err := fullDisabled.Validate(); err == nil {
		t.Fatalf("expected full containment with sandbox disabled to fail validation")
	}

	// Native mode works even when PATH has no container engine binaries.
	t.Setenv("PATH", "/usr/bin:/bin")
	if runtime.GOOS == "darwin" {
		if drv, err := ServerSupport(Policy{Enabled: true, Containment: ContainmentNative, Driver: "auto"}); err != nil || drv != "seatbelt" {
			t.Fatalf("expected native darwin seatbelt without container engine, got drv=%q err=%v", drv, err)
		}
	}
}
