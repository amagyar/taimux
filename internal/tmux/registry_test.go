package tmux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRegistryRejectsUnsafeStateAndCorruption(t *testing.T) {
	dir := t.TempDir()
	unsafe := filepath.Join(dir, "unsafe")
	if err := os.Mkdir(unsafe, 0755); err != nil {
		t.Fatal(err)
	}
	c := &Client{Socket: "registry-test", stateDirectory: unsafe}
	if _, err := c.readRegistry(); err == nil {
		t.Fatal("accepted world-readable state")
	}
	safe := filepath.Join(dir, "safe")
	c.stateDirectory = safe
	r, err := c.readRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.writeRegistry(r); err != nil {
		t.Fatal(err)
	}
	ns, err := c.registryDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ns, "registry.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.sessionClient(context.Background(), "x"); err == nil {
		t.Fatal("corrupt registry fell through to legacy socket")
	}
}

func TestConcurrentSessionCreationAndIdentity(t *testing.T) {
	requireUnixSocket(t)
	c, err := NewClient("", fmt.Sprintf("taimux-registry-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	t.Cleanup(func() { c.KillAll(context.Background()) })
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Start(ctx, StartOptions{Name: "same", Command: []string{"/bin/sh"}})
			if err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Fatalf("concurrent starts succeeded %d times", success)
	}
	r, err := c.readRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rec := r.Sessions["same"]
	if rec.ID == "" || rec.Server.Start == "" || rec.TmuxID == "" {
		t.Fatal("incomplete identity")
	}
	other := &Client{Binary: c.Binary, Socket: c.Socket + "-other"}
	otherRegistry, err := other.readRegistry()
	if err != nil || len(otherRegistry.Sessions) != 0 {
		t.Fatalf("namespace collision: %+v %v", otherRegistry, err)
	}
	b, err := c.sessionClient(ctx, "same")
	if err != nil {
		t.Fatal(err)
	}
	// A mismatched process identity must not authorize any signal or endpoint fallback.
	bad := rec
	bad.Server.Start = "different-process"
	r.Sessions["same"] = bad
	if err := c.writeRegistry(r); err != nil {
		t.Fatal(err)
	}
	if err := c.Kill(ctx, "same"); err == nil {
		t.Fatal("mismatched process identity authorized kill")
	}
	raw := *c
	raw.bound = true
	if !raw.HasSession(ctx, "same") {
		t.Fatal("identity mismatch killed original session")
	}
	r.Sessions["same"] = rec
	if err := c.writeRegistry(r); err != nil {
		t.Fatal(err)
	}
	if err := c.EmergencyKill(ctx, "same", "incorrect-id"); err == nil {
		t.Fatal("wrong emergency identity accepted")
	}
	if err := c.Kill(ctx, "same"); err != nil {
		t.Fatal(err)
	}
	next, err := c.Start(ctx, StartOptions{Name: "same", Command: []string{"/bin/sh"}})
	if err != nil {
		t.Fatal(err)
	}
	if next.ID == rec.ID {
		t.Fatal("reused immutable identity")
	}
	if b.HasSession(ctx, "same") {
		t.Fatal("old bound client redirected to reused name")
	}
	if err := c.EmergencyKill(ctx, "same", rec.ID); err == nil {
		t.Fatal("stale watcher killed new session")
	}
	if !c.HasSession(ctx, "same") {
		t.Fatal("new session lost")
	}
}

func TestProcessIdentityPreventsPIDReuseSignals(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	identity, err := identifyProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	wrong := identity
	wrong.Start += "mismatch"
	if err := terminateProcesses(context.Background(), []processIdentity{wrong}); err != nil {
		t.Fatal(err)
	}
	if !identity.matches() {
		t.Fatal("signalled a mismatched process identity")
	}
	if err := terminateProcesses(context.Background(), []processIdentity{identity}); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyNamespaceDiscoveryAndKillIsolation(t *testing.T) {
	requireUnixSocket(t)
	c, err := NewClient("", fmt.Sprintf("taimux-legacy-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewClient("", c.Socket+"-other")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { c.KillAll(ctx); other.KillAll(ctx) })
	raw := *c
	raw.bound = true
	if _, stderr, err := raw.runDirect(ctx, true, "new-session", "-d", "-s", "legacy", "/bin/sh"); err != nil {
		t.Fatalf("legacy start: %v %s", err, stderr)
	}
	if _, err := other.Start(ctx, StartOptions{Name: "untouched", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	list, err := c.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Protection != "legacy_unverified" {
		t.Fatalf("incorrect legacy protection: %+v", list)
	}
	pidText, _, err := raw.runDirect(ctx, false, "display-message", "-p", "-t", "=legacy:", "#{pid}")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(pidText))
	if err != nil {
		t.Fatal(err)
	}
	server, err := identifyProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.KillAll(ctx); err != nil {
		t.Fatal(err)
	}
	if !other.HasSession(ctx, "untouched") {
		t.Fatal("namespace kill affected another namespace")
	}
	if err := c.EmergencyKill(ctx, "already-ended", strings.Repeat("0", 32), fmt.Sprintf("%d:%s", server.PID, server.Start)); err != nil {
		t.Fatal(err)
	}
}

func TestVersionedRegistryAndContainerOwnership(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "safe")
	c := &Client{Socket: "versioned-reg-test", stateDirectory: dir}
	ns, err := c.registryDir()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Existing v1 native record remains readable.
	v1JSON := `{
  "version": 1,
  "namespace": "versioned-reg-test",
  "sessions": {
    "legacy-native": {
      "id": "abc123",
      "name": "legacy-native",
      "policy_version": 1,
      "protected": false,
      "server": {"pid": 4242, "start": "100"},
      "tmux_id": "$1"
    }
  }
}`
	if err := os.WriteFile(filepath.Join(ns, "registry.json"), []byte(v1JSON), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := c.readRegistry()
	if err != nil {
		t.Fatalf("expected v1 native registry to remain readable: %v", err)
	}
	rec := r.Sessions["legacy-native"]
	if rec.effectiveTransport() != transportNative || rec.effectiveExecutionMode() != "native" || rec.effectiveCleanupScope() != CleanupScopeProcessTree {
		t.Fatalf("unexpected effective metadata for v1 native record: %+v", rec)
	}

	// 2. Unknown transport fails explicitly.
	unknownTransportJSON := `{
  "version": 2,
  "namespace": "versioned-reg-test",
  "sessions": {
    "bad": {
      "id": "abc123",
      "name": "bad",
      "transport": "remote-ssh",
      "transport_version": 1,
      "policy_version": 1,
      "protected": true,
      "tmux_id": "$1"
    }
  }
}`
	if err := os.WriteFile(filepath.Join(ns, "registry.json"), []byte(unknownTransportJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.readRegistry(); err == nil || !strings.Contains(err.Error(), "unsupported transport") {
		t.Fatalf("expected unsupported transport error, got %v", err)
	}

	// 3. Unknown container transport version fails explicitly.
	unknownVerJSON := `{
  "version": 2,
  "namespace": "versioned-reg-test",
  "sessions": {
    "badver": {
      "id": "abc123",
      "name": "badver",
      "execution_mode": "full",
      "transport": "container",
      "transport_version": 99,
      "policy_version": 1,
      "protected": true,
      "tmux_id": "$1",
      "runtime": {
        "engine": "podman",
        "container_id": "cid-1",
        "ownership_label": "own-1",
        "image_id": "sha256:deadbeef",
        "socket_path": "/run/taimux/tmux.sock"
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(ns, "registry.json"), []byte(unknownVerJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.readRegistry(); err == nil || !strings.Contains(err.Error(), "unsupported container transport version") {
		t.Fatalf("expected unsupported container transport version error, got %v", err)
	}

	// 4. Contained record with synthesized host PID must be rejected.
	synthPIDJSON := `{
  "version": 2,
  "namespace": "versioned-reg-test",
  "sessions": {
    "synth": {
      "id": "abc123",
      "name": "synth",
      "execution_mode": "full",
      "transport": "container",
      "transport_version": 1,
      "policy_version": 1,
      "protected": true,
      "server": {"pid": 1234, "start": "1"},
      "tmux_id": "$1",
      "runtime": {
        "engine": "podman",
        "container_id": "cid-1",
        "ownership_label": "own-1",
        "image_id": "sha256:deadbeef",
        "socket_path": "/run/taimux/tmux.sock"
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(ns, "registry.json"), []byte(synthPIDJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.readRegistry(); err == nil || !strings.Contains(err.Error(), "must not be synthesized") {
		t.Fatalf("expected synthesized host PID rejection, got %v", err)
	}

	// 5. Valid container record: verify ownership rejects replacement container ID or changed engine context.
	fullRec := sessionRecord{
		ID:               "sess-full-1",
		Name:             "contained",
		ExecutionMode:    "full",
		Transport:        transportContainer,
		TransportVersion: transportVersionV1,
		CleanupScope:     CleanupScopeContainer,
		PolicyVersion:    policyVersion,
		Protected:        true,
		Driver:           "podman",
		TmuxID:           "$1",
		Runtime: &containerRuntime{
			Engine:         "podman",
			EngineContext:  "podman-apple",
			ContainerID:    "cid-immutable-1",
			ContainerName:  "taimux-contained",
			OwnershipLabel: "own-token-1",
			ImageID:        "sha256:img1",
			SocketPath:     "/run/taimux/tmux.sock",
		},
	}
	validReg := registry{Version: registryVersionCurrent, Namespace: c.Socket, Sessions: map[string]sessionRecord{"contained": fullRec}}
	if err := c.writeRegistry(validReg); err != nil {
		t.Fatal(err)
	}
	if _, err := c.readRegistry(); err != nil {
		t.Fatalf("expected valid container registry to read cleanly: %v", err)
	}

	// Replacement container with same name but different ID must fail.
	c.containerInspector = func(_ context.Context, _ *containerRuntime) (containerInspection, error) {
		return containerInspection{
			Exists:        true,
			Running:       true,
			ContainerID:   "cid-replacement-2",
			EngineContext: "podman-apple",
			ImageID:       "sha256:img1",
			Labels:        map[string]string{"taimux.session_id": "sess-full-1", "taimux.namespace": c.Socket, "taimux.ownership": "own-token-1"},
		}, nil
	}
	if err := c.verifyContainerOwnership(context.Background(), fullRec); err == nil || !strings.Contains(err.Error(), "identity mismatch") {
		t.Fatalf("expected container ID mismatch error, got %v", err)
	}

	// Changed engine context must fail.
	c.containerInspector = func(_ context.Context, _ *containerRuntime) (containerInspection, error) {
		return containerInspection{
			Exists:        true,
			Running:       true,
			ContainerID:   "cid-immutable-1",
			EngineContext: "podman-other-vm",
			ImageID:       "sha256:img1",
			Labels:        map[string]string{"taimux.session_id": "sess-full-1", "taimux.namespace": c.Socket, "taimux.ownership": "own-token-1"},
		}, nil
	}
	if err := c.verifyContainerOwnership(context.Background(), fullRec); err == nil || !strings.Contains(err.Error(), "engine context changed") {
		t.Fatalf("expected engine context changed error, got %v", err)
	}

	// Matching immutable identity, context, image, and labels succeeds.
	c.containerInspector = func(_ context.Context, _ *containerRuntime) (containerInspection, error) {
		return containerInspection{
			Exists:        true,
			Running:       true,
			ContainerID:   "cid-immutable-1",
			EngineContext: "podman-apple",
			ImageID:       "sha256:img1",
			Labels:        map[string]string{"taimux.session_id": "sess-full-1", "taimux.namespace": c.Socket, "taimux.ownership": "own-token-1"},
		}, nil
	}
	if err := c.verifyContainerOwnership(context.Background(), fullRec); err != nil {
		t.Fatalf("expected matching container ownership to pass, got %v", err)
	}
}

func TestDiscoverNamespaces(t *testing.T) {
	base := t.TempDir()

	// Non-existent root returns empty without creating anything.
	missing := filepath.Join(base, "does-not-exist")
	got, err := DiscoverNamespacesIn(missing)
	if err != nil {
		t.Fatalf("missing root returned error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty namespaces for missing root, got %v", got)
	}
	if _, statErr := os.Stat(missing); !os.IsNotExist(statErr) {
		t.Fatalf("DiscoverNamespacesIn created missing directory")
	}

	// Unsafe (world-readable) root is rejected.
	unsafeRoot := filepath.Join(base, "unsafe-root")
	if err := os.Mkdir(unsafeRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := DiscoverNamespacesIn(unsafeRoot); err == nil {
		t.Fatal("expected error for world-readable state root")
	}

	// Symlinked root is rejected.
	safeRoot := filepath.Join(base, "state")
	if err := os.Mkdir(safeRoot, 0700); err != nil {
		t.Fatal(err)
	}
	linkRoot := filepath.Join(base, "state-link")
	if err := os.Symlink(safeRoot, linkRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := DiscoverNamespacesIn(linkRoot); err == nil {
		t.Fatal("expected error for symlinked state root")
	}

	// Empty safe root returns empty.
	got, err = DiscoverNamespacesIn(safeRoot)
	if err != nil || len(got) != 0 {
		t.Fatalf("expected empty namespaces for empty root, got %v err=%v", got, err)
	}

	// Populate two active namespaces and one empty (terminated) namespace via Client.writeRegistry.
	for _, ns := range []string{"project-b", "taimux"} {
		c := &Client{Socket: ns, stateDirectory: safeRoot}
		r, err := c.readRegistry()
		if err != nil {
			t.Fatal(err)
		}
		r.Sessions["dev"] = sessionRecord{
			ID:     "0123456789abcdef0123456789abcdef",
			Name:   "dev",
			TmuxID: "$0",
			Server: processIdentity{PID: 1234, Start: "now"},
		}
		if err := c.writeRegistry(r); err != nil {
			t.Fatal(err)
		}
	}
	emptyClient := &Client{Socket: "empty-ns", stateDirectory: safeRoot}
	emptyReg, err := emptyClient.readRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if err := emptyClient.writeRegistry(emptyReg); err != nil {
		t.Fatal(err)
	}

	// Add non-registry snapshots dir, unsafe subdir, symlinked subdir, and hash-mismatched subdir.
	if err := os.Mkdir(filepath.Join(safeRoot, "snapshots"), 0700); err != nil {
		t.Fatal(err)
	}
	unsafeSub := filepath.Join(safeRoot, "000000000000000000000000")
	if err := os.Mkdir(unsafeSub, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(unsafeSub, "registry.json"), []byte(`{"version":2,"namespace":"evil","sessions":{}}`), 0600)

	mismatched := filepath.Join(safeRoot, "111111111111111111111111")
	if err := os.Mkdir(mismatched, 0700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(mismatched, "registry.json"), []byte(`{"version":2,"namespace":"spoofed","sessions":{}}`), 0600)

	symlinkTarget := filepath.Join(base, "outside")
	if err := os.Mkdir(symlinkTarget, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(symlinkTarget, filepath.Join(safeRoot, "222222222222222222222222")); err != nil {
		t.Fatal(err)
	}

	got, err = DiscoverNamespacesIn(safeRoot)
	if err != nil {
		t.Fatalf("DiscoverNamespacesIn failed: %v", err)
	}
	if len(got) != 2 || got[0] != "project-b" || got[1] != "taimux" {
		t.Fatalf("expected [project-b taimux], got %v", got)
	}
}
