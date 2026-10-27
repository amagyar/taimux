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
