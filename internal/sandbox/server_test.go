package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProtectedDriverFailsClosed(t *testing.T) {
	for _, driver := range []string{"", "none", "custom", "unknown"} {
		if _, err := ServerSupport(Policy{Enabled: true, Driver: driver}); err == nil {
			t.Errorf("accepted non-enforcing driver %q", driver)
		}
	}
	if runtime.GOOS == "linux" {
		if _, err := ServerSupport(Policy{Enabled: true, Driver: "bwrap", AllowNetwork: true}); err == nil {
			t.Fatal("allowed networking without local endpoint isolation")
		}
	}
}
func TestServerLaunchBoundary(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native platform")
	}
	driver, err := ResolveDriver("auto", runtime.GOOS)
	if err != nil || !driver.Available() {
		t.Skip("native backend not installed")
	}
	run := t.TempDir()
	state := t.TempDir()
	workspace := t.TempDir()
	spec, err := ServerLaunch(context.Background(), "/usr/bin/tmux", filepath.Join(run, "tmux.sock"), run, state, Policy{Enabled: true, Driver: "auto", WritablePaths: []string{workspace, "/tmp"}, WorkDir: workspace}, "/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	defer spec.Close()
	joined := strings.Join(spec.Args, " ")
	if !strings.Contains(joined, "/usr/bin/tmux -D -S ") {
		t.Fatalf("server is not confined: %s", joined)
	}
	if runtime.GOOS == "darwin" {
		for _, need := range []string{"(deny network-outbound (with errno ENOENT) (remote unix-socket))", `(deny file-write* (subpath "` + state + `"))`, `path-literal "` + filepath.Join(run, "tmux.sock") + `"`} {
			if !strings.Contains(joined, need) {
				t.Fatalf("missing boundary %s", need)
			}
		}
	} else {
		for _, need := range []string{"--unshare-pid", "--unshare-net", "--new-session", "--seccomp 3", "--tmpfs " + state} {
			if !strings.Contains(joined, need) {
				t.Errorf("missing %s", need)
			}
		}
		if len(spec.Files) != 1 {
			t.Fatal("no inherited seccomp filter")
		}
		fi, err := spec.Files[0].Stat()
		if err != nil || fi.Size() < 72 || fi.Size()%8 != 0 {
			t.Fatalf("bad BPF program: %v %v", fi, err)
		}
	}
}
func TestDockerImagePreflight(t *testing.T) {
	// Run a deterministic substitute for the image-tools probe; this test does
	// not need a Docker daemon and never enables an unverified transport.
	good := func(string, ...string) *exec.Cmd { return exec.Command("/bin/sh", "-c", "exit 0") }
	bad := func(string, ...string) *exec.Cmd { return exec.Command("/bin/sh", "-c", "exit 1") }
	if err := CheckServerImage(good, "test-image", "/bin/sh"); err != nil {
		t.Fatal(err)
	}
	if err := CheckServerImage(bad, "test-image", "/missing-shell"); err == nil || !strings.Contains(err.Error(), "tmux") {
		t.Fatal("missing image tools were not reported")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := ServerSupport(Policy{Enabled: true, Driver: "auto"}); err == nil {
		t.Fatal("missing native executable accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, launchErr := ServerLaunch(context.Background(), "/usr/bin/tmux", "/unused/socket", dir, dir, Policy{Enabled: true, Driver: "docker", DockerImage: "test-image"}, "/bin/sh")
	if launchErr == nil || !strings.Contains(launchErr.Error(), "transport") {
		t.Fatalf("image tools enabled an unverified container transport: %v", launchErr)
	}
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, launchErr = ServerLaunch(context.Background(), "/usr/bin/tmux", "/unused/socket", dir, dir, Policy{Enabled: true, Driver: "docker", DockerImage: "test-image"}, "/missing-shell")
	if launchErr == nil || !strings.Contains(launchErr.Error(), "/missing-shell") {
		t.Fatalf("missing requested image executable not reported: %v", launchErr)
	}
	if _, err := ServerSupport(Policy{Enabled: true, Driver: "docker"}); err == nil || !strings.Contains(err.Error(), "transport") {
		t.Fatalf("unverified container transport accepted: %v", err)
	}
}
