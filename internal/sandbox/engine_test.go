package sandbox

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type fakeRunner struct {
	bins    map[string]string
	runFunc func(ctx context.Context, name string, args ...string) (string, string, error)
	calls   [][]string
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if p, ok := f.bins[name]; ok {
		return p, nil
	}
	return "", errors.New("executable file not found in $PATH")
}

func (f *fakeRunner) Run(ctx context.Context, name string, args ...string) (string, string, error) {
	call := append([]string{name}, args...)
	f.calls = append(f.calls, call)
	if f.runFunc != nil {
		return f.runFunc(ctx, name, args...)
	}
	return "", "", nil
}

func TestEngineAdapterCapabilityGateAndFixtures(t *testing.T) {
	p := Policy{Enabled: true, Containment: ContainmentFull, Engine: EnginePodman, AllowNetwork: false}

	// 1. Missing engine fails with actionable error and no native fallback.
	missingRunner := &fakeRunner{bins: map[string]string{}}
	if _, _, err := ResolveFullEngine(context.Background(), p, "darwin", missingRunner, DefaultCapabilityMatrix); err == nil || !strings.Contains(err.Error(), "not installed") || !strings.Contains(err.Error(), "refusing native fallback") {
		t.Fatalf("expected missing engine error without native fallback, got %v", err)
	}

	// 2. Installed engine with unavailable VM fails with actionable VM message.
	vmDownRunner := &fakeRunner{
		bins: map[string]string{"podman": "/opt/podman/bin/podman"},
		runFunc: func(_ context.Context, _ string, _ ...string) (string, string, error) {
			return "", "Cannot connect to Podman. Please verify your connection to the Linux system", errors.New("exit status 125")
		},
	}
	if _, _, err := ResolveFullEngine(context.Background(), p, "darwin", vmDownRunner, DefaultCapabilityMatrix); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("expected unreachable VM error, got %v", err)
	}

	// 3. Unverified combination (e.g. docker on darwin) is rejected even if binary is installed & reachable.
	healthyRunner := &fakeRunner{
		bins: map[string]string{"docker": "/usr/local/bin/docker", "podman": "/usr/bin/podman"},
		runFunc: func(_ context.Context, name string, _ ...string) (string, string, error) {
			if strings.HasSuffix(name, "docker") {
				return `{"ID":"docker-linux-id","Name":"linux-host"}`, "", nil
			}
			return `{"host":{"hostname":"test-vm","remoteSocket":{"path":"/run/podman.sock"}}}`, "", nil
		},
	}
	dockerPolicy := Policy{Enabled: true, Containment: ContainmentFull, Engine: EngineDocker, AllowNetwork: false}
	if _, _, err := ResolveFullEngine(context.Background(), dockerPolicy, "darwin", healthyRunner, DefaultCapabilityMatrix); err == nil || !strings.Contains(err.Error(), "not been verified") {
		t.Fatalf("expected unverified docker/darwin error, got %v", err)
	}

	// 3b. Verified Linux podman and docker combinations succeed for both AllowNetwork=false and true.
	for _, tc := range []struct {
		engine       string
		allowNetwork bool
	}{
		{EnginePodman, false},
		{EnginePodman, true},
		{EngineDocker, false},
		{EngineDocker, true},
	} {
		lp := Policy{Enabled: true, Containment: ContainmentFull, Engine: tc.engine, AllowNetwork: tc.allowNetwork}
		a, st, err := ResolveFullEngine(context.Background(), lp, "linux", healthyRunner, DefaultCapabilityMatrix)
		if err != nil {
			t.Fatalf("expected verified %s/linux (allow_network=%v) to succeed: %v", tc.engine, tc.allowNetwork, err)
		}
		if a.Engine != tc.engine || !st.Reachable {
			t.Fatalf("unexpected resolved engine/status for %s/linux: %+v %+v", tc.engine, a, st)
		}
	}

	// 4. Verified combination succeeds and extracts stable EngineContext.
	adapter, status, err := ResolveFullEngine(context.Background(), p, "darwin", healthyRunner, DefaultCapabilityMatrix)
	if err != nil {
		t.Fatalf("expected verified podman/darwin to succeed: %v", err)
	}
	if adapter.Engine != EnginePodman || !status.Reachable || status.Context != "podman:test-vm@/run/podman.sock" {
		t.Fatalf("unexpected resolved engine/status: %+v %+v", adapter, status)
	}

	// 5. Structured-argv isolation: arguments with shell metacharacters are passed verbatim as separate argv elements.
	metacharArgs := []string{"exec", "cid-1", "--", "tmux", "display-message", "-p", "$(touch /tmp/pwn); echo 'a b'"}
	if _, _, err := adapter.Run(context.Background(), metacharArgs...); err != nil {
		t.Fatalf("adapter.Run failed: %v", err)
	}
	lastCall := healthyRunner.calls[len(healthyRunner.calls)-1]
	wantCall := append([]string{"/usr/bin/podman"}, metacharArgs...)
	if !reflect.DeepEqual(lastCall, wantCall) {
		t.Fatalf("argv was altered or shell-wrapped:\ngot:  %#v\nwant: %#v", lastCall, wantCall)
	}
}
