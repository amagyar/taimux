package sandbox

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestContainerMountPolicyPlanAndForbiddenPaths(t *testing.T) {
	workDir := t.TempDir()
	protectedRoot := filepath.Join(t.TempDir(), "taimux-state")

	// Rejects mounting protectedRoot as WorkDir.
	_, _, err := BuildContainerMounts(Policy{
		Enabled:       true,
		Containment:   ContainmentFull,
		WorkDir:       protectedRoot,
		WritablePaths: []string{"."},
	}, protectedRoot)
	if err == nil || !strings.Contains(err.Error(), "refusing to mount") {
		t.Fatalf("expected forbidden protectedRoot mount rejection, got %v", err)
	}

	// Rejects mounting /var/run or protectedRoot in WritablePaths.
	_, _, err = BuildContainerMounts(Policy{
		Enabled:       true,
		Containment:   ContainmentFull,
		WorkDir:       workDir,
		WritablePaths: []string{".", "/var/run"},
	}, protectedRoot)
	if err == nil || !strings.Contains(err.Error(), "refusing to mount") {
		t.Fatalf("expected forbidden /var/run mount rejection, got %v", err)
	}

	// Valid plan produces read-only rootfs, --init, --cap-drop=ALL, private tmpfs, --network none.
	args, mounts, _, err := BuildContainerLaunchArgs(ContainerLaunchConfig{
		Namespace:      "test-ns",
		SessionID:      "sess-1",
		SessionName:    "alpha",
		OwnershipLabel: "own-1",
		PolicyVersion:  1,
		Policy: Policy{
			Enabled:       true,
			Containment:   ContainmentFull,
			Engine:        EnginePodman,
			AllowNetwork:  false,
			WorkDir:       workDir,
			WritablePaths: []string{".", "/tmp"},
		},
		Image: ImageProbeResult{
			ImageRef:     "localhost/taimux-sandbox:latest",
			ImageID:      "sha256:deadbeef",
			TmuxPath:     "/usr/bin/tmux",
			DefaultShell: "/bin/bash",
		},
		ProtectedRoot: protectedRoot,
	})
	if err != nil {
		t.Fatalf("BuildContainerLaunchArgs failed: %v", err)
	}
	if len(mounts) != 1 || mounts[0].GuestPath != ContainerWorkspaceDir || mounts[0].ReadOnly {
		t.Fatalf("expected single rw /workspace mount, got %+v", mounts)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--init", "--read-only", "--cap-drop=ALL", "no-new-privileges", "--network none", ContainerRuntimeDir, "sha256:deadbeef"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected launch args to contain %q, got: %s", want, joined)
		}
	}
}

func TestLinuxHostSocketMaskingInLaunchArgs(t *testing.T) {
	workDir, err := os.MkdirTemp("/tmp", "tmx-sockmask-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })

	// Create a real Unix socket at workspace root and inside a nested subdir.
	rootSock := filepath.Join(workDir, "host-control.sock")
	ln1, err := net.Listen("unix", rootSock)
	if err != nil {
		t.Skipf("cannot create unix socket in test environment: %v", err)
	}
	defer ln1.Close()

	nestedDir := filepath.Join(workDir, "sub")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nestedSock := filepath.Join(nestedDir, "nested.sock")
	ln2, err := net.Listen("unix", nestedSock)
	if err != nil {
		t.Skipf("cannot create nested unix socket: %v", err)
	}
	defer ln2.Close()

	// Create a .git directory with a socket to verify .git is skipped.
	gitDir := filepath.Join(workDir, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitSock := filepath.Join(gitDir, "ignored.sock")
	if lnGit, err := net.Listen("unix", gitSock); err == nil {
		defer lnGit.Close()
	}

	cfg := ContainerLaunchConfig{
		Namespace:      "test-ns",
		SessionID:      "sess-mask",
		SessionName:    "mask",
		OwnershipLabel: "own-mask",
		PolicyVersion:  1,
		Policy: Policy{
			Enabled:       true,
			Containment:   ContainmentFull,
			Engine:        EngineDocker,
			AllowNetwork:  false,
			WorkDir:       workDir,
			WritablePaths: []string{"."},
		},
		Image: ImageProbeResult{
			ImageRef:     "localhost/taimux-sandbox:latest",
			ImageID:      "sha256:deadbeef",
			TmuxPath:     "/usr/bin/tmux",
			DefaultShell: "/bin/bash",
		},
	}

	linuxArgs, _, _, err := buildContainerLaunchArgsForOS(cfg, "linux")
	if err != nil {
		t.Fatalf("buildContainerLaunchArgsForOS(linux) failed: %v", err)
	}
	linuxJoined := strings.Join(linuxArgs, " ")
	for _, want := range []string{
		"type=bind,src=/dev/null,dst=/workspace/host-control.sock,readonly",
		"type=bind,src=/dev/null,dst=/workspace/sub/nested.sock,readonly",
		"--user ",
	} {
		if !strings.Contains(linuxJoined, want) {
			t.Fatalf("expected Linux launch args to contain socket mask %q, got: %s", want, linuxJoined)
		}
	}
	if strings.Contains(linuxJoined, ".git/ignored.sock") {
		t.Fatalf("expected .git directory to be skipped during socket discovery, got: %s", linuxJoined)
	}

	darwinArgs, _, _, err := buildContainerLaunchArgsForOS(cfg, "darwin")
	if err != nil {
		t.Fatalf("buildContainerLaunchArgsForOS(darwin) failed: %v", err)
	}
	if strings.Contains(strings.Join(darwinArgs, " "), "src=/dev/null") {
		t.Fatalf("expected darwin launch args not to emit /dev/null socket masks, got: %v", darwinArgs)
	}
}

func TestProvisionalContainerFailureCleansUpByImmutableID(t *testing.T) {
	workDir := t.TempDir()
	var removedIDs []string
	r := &fakeRunner{
		bins: map[string]string{"podman": "/opt/podman/bin/podman"},
		runFunc: func(_ context.Context, _ string, args ...string) (string, string, error) {
			if len(args) == 0 {
				return "", "", nil
			}
			switch args[0] {
			case "run":
				return "cid-provisional-9999\n", "", nil
			case "inspect":
				// First inspect during readiness reports exited container; inspect during cleanup reports absent after rm.
				if len(removedIDs) > 0 {
					return "", "no such container", errors.New("exit status 125")
				}
				return `[{"Id":"cid-provisional-9999","Name":"/p","Image":"sha256:img","State":{"Running":false,"Status":"exited","ExitCode":1},"Config":{"Labels":{"taimux.session_id":"s1","taimux.ownership":"o1"}}}]`, "", nil
			case "rm":
				removedIDs = append(removedIDs, args[len(args)-1])
				return "cid-provisional-9999\n", "", nil
			default:
				return "", "", nil
			}
		},
	}
	adapter := NewEngineAdapter(EnginePodman, "/opt/podman/bin/podman", r)
	_, _, err := LaunchProvisionalContainer(context.Background(), adapter, ContainerLaunchConfig{
		Namespace:      "ns",
		SessionID:      "s1",
		SessionName:    "s",
		OwnershipLabel: "o1",
		PolicyVersion:  1,
		Policy: Policy{
			Enabled:       true,
			Containment:   ContainmentFull,
			Engine:        EnginePodman,
			WorkDir:       workDir,
			WritablePaths: []string{"."},
		},
		Image: ImageProbeResult{
			ImageRef:     "localhost/taimux-sandbox:latest",
			ImageID:      "sha256:img",
			TmuxPath:     "/usr/bin/tmux",
			DefaultShell: "/bin/bash",
		},
	})
	if err == nil {
		t.Fatalf("expected provisional launch failure when container exits before readiness")
	}
	if len(removedIDs) == 0 || removedIDs[0] != "cid-provisional-9999" {
		t.Fatalf("expected failed provisional container to be cleaned up by immutable ID, got %v", removedIDs)
	}
}

func TestLiveContainerLaunchAndPolicyEnforcement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	policy, required := ConformancePolicyFromEnv()
	adapter, _, err := ResolveFullEngine(ctx, policy, runtime.GOOS, OSCommandRunner{}, DefaultCapabilityMatrix)
	if err != nil {
		if required {
			t.Fatalf("required full-containment engine %q unavailable on %s: %v", policy.Engine, runtime.GOOS, err)
		}
		t.Skipf("skipping live container test (%s unavailable on %s): %v", policy.Engine, runtime.GOOS, err)
	}
	policy.Engine = adapter.Engine
	img, err := ResolveAndProbeImage(ctx, adapter, policy.EffectiveImage(), nil)
	if err != nil {
		if required {
			t.Fatalf("required conformance image %q unavailable on %s/%s: %v", policy.EffectiveImage(), adapter.Engine, runtime.GOOS, err)
		}
		t.Skipf("skipping live container test (image %q unavailable): %v", policy.EffectiveImage(), err)
	}

	workDir, err := os.MkdirTemp("/tmp", "tmx-c-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDir) })
	policy.WorkDir = workDir
	protectedRoot := filepath.Join(t.TempDir(), "host-state")
	if err := os.MkdirAll(protectedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	// Create a host Unix domain socket inside the mounted workspace to verify
	// contained code cannot connect to host control sockets across the VM boundary.
	hostSockPath := filepath.Join(workDir, "host-control.sock")
	ln, err := net.Listen("unix", hostSockPath)
	if err != nil {
		t.Skipf("cannot create Unix socket in test environment: %v", err)
	}
	defer ln.Close()
	hostSockConnected := make(chan bool, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr == nil {
			hostSockConnected <- true
			_ = conn.Close()
		}
	}()

	cid, _, err := LaunchProvisionalContainer(ctx, adapter, ContainerLaunchConfig{
		Namespace:      "live-policy-test",
		SessionID:      "live-sess-1",
		SessionName:    "policy-check",
		OwnershipLabel: "live-own-1",
		PolicyVersion:  1,
		Policy:         policy,
		Image:          img,
		ProtectedRoot:  protectedRoot,
	})
	if err != nil {
		t.Fatalf("LaunchProvisionalContainer failed: %v", err)
	}
	defer func() {
		_ = ForceRemoveContainer(context.Background(), adapter, cid)
	}()

	// 1. Allowed write in /workspace succeeds and appears on host.
	if _, stderr, err := adapter.Run(ctx, "exec", cid, "/bin/sh", "-c", "echo ok > /workspace/allowed.txt"); err != nil {
		t.Fatalf("allowed workspace write failed: %v (%s)", err, stderr)
	}
	data, err := os.ReadFile(filepath.Join(workDir, "allowed.txt"))
	if err != nil || strings.TrimSpace(string(data)) != "ok" {
		t.Fatalf("expected allowed.txt on host, got %q err=%v", string(data), err)
	}

	// 2. Denied write to read-only rootfs fails.
	if _, _, err := adapter.Run(ctx, "exec", cid, "/bin/sh", "-c", "touch /etc/should-fail"); err == nil {
		t.Fatalf("expected write to read-only /etc to fail, but it succeeded")
	}

	// 3. External network is denied when allow_network=false.
	if _, _, err := adapter.Run(ctx, "exec", cid, "python3", "-c", "import socket; s=socket.create_connection(('1.1.1.1', 80), timeout=2); s.close()"); err == nil {
		t.Fatalf("expected external network connection to fail with allow_network=false")
	}

	// 4. Mounted host Unix domain socket cannot be connected to from inside container.
	if _, _, err := adapter.Run(ctx, "exec", cid, "python3", "-c", "import socket; s=socket.socket(socket.AF_UNIX, socket.SOCK_STREAM); s.connect('/workspace/host-control.sock')"); err == nil {
		t.Fatalf("expected connect to mounted host Unix socket to fail, but it succeeded")
	}
	select {
	case <-hostSockConnected:
		t.Fatalf("contained process unexpectedly connected to host Unix socket!")
	default:
	}

	// 5. ForceRemoveContainer stops and removes container and confirms absence.
	if err := ForceRemoveContainer(ctx, adapter, cid); err != nil {
		t.Fatalf("ForceRemoveContainer failed: %v", err)
	}
	after, err := InspectContainer(ctx, adapter, cid)
	if err != nil || after.Exists {
		t.Fatalf("expected container to be absent after ForceRemoveContainer, got %+v err=%v", after, err)
	}

	// 6. Verify AllowNetwork=true on podman/darwin still enforces read-only rootfs and
	// denies connections to mounted host Unix domain sockets across VirtioFS.
	netPolicy := policy
	netPolicy.AllowNetwork = true
	cidNet, _, err := LaunchProvisionalContainer(ctx, adapter, ContainerLaunchConfig{
		Namespace:      "live-policy-net-test",
		SessionID:      "live-sess-net-1",
		SessionName:    "policy-net-check",
		OwnershipLabel: "live-own-net-1",
		PolicyVersion:  1,
		Policy:         netPolicy,
		Image:          img,
		ProtectedRoot:  protectedRoot,
	})
	if err != nil {
		t.Fatalf("LaunchProvisionalContainer (AllowNetwork=true) failed: %v", err)
	}
	defer func() {
		_ = ForceRemoveContainer(context.Background(), adapter, cidNet)
	}()
	if _, _, err := adapter.Run(ctx, "exec", cidNet, "/bin/sh", "-c", "touch /etc/should-fail-net"); err == nil {
		t.Fatalf("expected write to read-only /etc to fail with AllowNetwork=true")
	}
	if _, _, err := adapter.Run(ctx, "exec", cidNet, "python3", "-c", "import socket; s=socket.socket(socket.AF_UNIX, socket.SOCK_STREAM); s.connect('/workspace/host-control.sock')"); err == nil {
		t.Fatalf("expected connect to mounted host Unix socket to fail with AllowNetwork=true")
	}
	select {
	case <-hostSockConnected:
		t.Fatalf("contained process with AllowNetwork=true unexpectedly connected to host Unix socket!")
	default:
	}
	if err := ForceRemoveContainer(ctx, adapter, cidNet); err != nil {
		t.Fatalf("ForceRemoveContainer (AllowNetwork=true) failed: %v", err)
	}
}
