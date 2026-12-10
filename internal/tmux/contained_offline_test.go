package tmux

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
)

func TestContainedExecAndTransportOfflineErrors(t *testing.T) {
	ctx := context.Background()
	c := &Client{Socket: "taimux-offline-contained-test"}

	if _, err := c.ExecContained(ctx, ExecOptions{Session: "", Command: "echo hi"}); err == nil || !strings.Contains(err.Error(), "session name") {
		t.Fatalf("expected empty session error, got %v", err)
	}
	if _, err := c.ExecContained(ctx, ExecOptions{Session: "dev", Command: "   "}); err == nil || !strings.Contains(err.Error(), "command") {
		t.Fatalf("expected empty command error, got %v", err)
	}

	// Non-contained record returns clear error from containerTransport.
	nativeBound := &Client{
		Socket: "taimux-offline-contained-test",
		bound:  true,
		record: &sessionRecord{Name: "dev", ID: "id1", ExecutionMode: sandbox.ContainmentNative},
	}

	// containerTransport missing runtime metadata fails cleanly.
	ctMissing := &containerTransport{client: nativeBound}
	if _, err := ctMissing.adapter(); err == nil || !strings.Contains(err.Error(), "missing container runtime") {
		t.Fatalf("expected missing runtime error, got %v", err)
	}

	// containerTransport rejects path traversal outside private runtime dir.
	containedBound := &Client{
		Socket: "taimux-offline-contained-test",
		bound:  true,
		record: &sessionRecord{
			Name:          "dev",
			ID:            "id2",
			ExecutionMode: sandbox.ContainmentFull,
			Runtime: &containerRuntime{
				Engine:      "podman",
				ContainerID: "deadbeef1234",
				SocketPath:  "/run/taimux/tmux.sock",
			},
		},
		containerAdapter: sandbox.NewEngineAdapter("podman", "/nonexistent/podman", nil),
	}
	ct := &containerTransport{client: containedBound}
	if _, err := ct.WritePrivateFile(ctx, "../escape", []byte("x")); err == nil {
		t.Fatalf("expected path traversal rejection in WritePrivateFile")
	}
	if _, err := ct.ReadPrivateFile(ctx, "../escape"); err == nil {
		t.Fatalf("expected path traversal rejection in ReadPrivateFile")
	}
	if err := ct.RemovePrivatePath(ctx, "../escape"); err == nil {
		t.Fatalf("expected path traversal rejection in RemovePrivatePath")
	}
}

func TestReconcileRemainingStates(t *testing.T) {
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-reconcile-states-%d", time.Now().UnixNano())

	// Fake container engine that confirms removal when `rm -f` is invoked.
	bin := filepath.Join(t.TempDir(), "fake-podman")
	marker := filepath.Join(t.TempDir(), "removed")
	script := `#!/bin/sh
case "$1" in
  inspect)
    if [ -f "` + marker + `" ]; then
      echo "no such container" >&2
      exit 1
    fi
    echo '[{"Id":"cid-stopped","Name":"/s","Image":"img","State":{"Running":false,"Status":"exited","Pid":0,"ExitCode":2},"Config":{"Labels":{}}}]'
    ;;
  rm)
    touch "` + marker + `"
    exit 0
    ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	c := &Client{
		Socket:           socket,
		containerAdapter: sandbox.NewEngineAdapter("podman", bin, nil),
		containerInspector: func(_ context.Context, rt *containerRuntime) (containerInspection, error) {
			switch rt.ContainerID {
			case "cid-stopped":
				return containerInspection{
					Exists:      true,
					Running:     false,
					ContainerID: "cid-stopped",
					ExitCode:    2,
					Labels: map[string]string{
						"taimux.session_id": "id-stopped",
						"taimux.ownership":  "own-stopped",
					},
				}, nil
			case "cid-teardown":
				return containerInspection{
					Exists:      true,
					Running:     true,
					ContainerID: "cid-teardown",
					Labels: map[string]string{
						"taimux.session_id": "id-teardown",
						"taimux.ownership":  "own-teardown",
					},
				}, nil
			default:
				return containerInspection{Exists: false}, nil
			}
		},
	}

	reg := registry{
		Version:   registryVersionCurrent,
		Namespace: socket,
		Sessions: map[string]sessionRecord{
			"stale-native": {
				ID:            "id-stale",
				Name:          "stale-native",
				TmuxID:        "$1",
				ExecutionMode: sandbox.ContainmentNative,
				PolicyVersion: policyVersion,
				Server:        processIdentity{PID: 99999999},
			},
			"stopped-full": {
				ID:               "id-stopped",
				Name:             "stopped-full",
				TmuxID:           "$2",
				ExecutionMode:    sandbox.ContainmentFull,
				Transport:        transportContainer,
				TransportVersion: transportVersionV1,
				CleanupScope:     CleanupScopeContainer,
				PolicyVersion:    policyVersion,
				Protected:        true,
				Runtime: &containerRuntime{
					Engine:         "podman",
					ContainerID:    "cid-stopped",
					OwnershipLabel: "own-stopped",
					ImageID:        "sha256:img1",
					SocketPath:     "/run/taimux/tmux.sock",
				},
			},
			"teardown-full": {
				ID:               "id-teardown",
				Name:             "teardown-full",
				TmuxID:           "$3",
				ExecutionMode:    sandbox.ContainmentFull,
				Transport:        transportContainer,
				TransportVersion: transportVersionV1,
				CleanupScope:     CleanupScopeContainer,
				PolicyVersion:    policyVersion,
				Protected:        true,
				TeardownState:    "failed",
				TeardownError:    "timeout",
				Runtime: &containerRuntime{
					Engine:         "podman",
					ContainerID:    "cid-teardown",
					OwnershipLabel: "own-teardown",
					ImageID:        "sha256:img1",
					SocketPath:     "/run/taimux/tmux.sock",
				},
			},
		},
	}
	if err := c.writeRegistry(reg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if dir, err := c.registryDir(); err == nil {
			_ = os.RemoveAll(dir)
		}
	})

	// 1. Non-pruning reconcile reports all 3 states without removing records.
	issues, err := c.Reconcile(ctx, false)
	if err != nil {
		t.Fatalf("Reconcile(false) failed: %v", err)
	}
	gotStates := map[string]string{}
	for _, iss := range issues {
		gotStates[iss.Session] = iss.State
	}
	for sess, want := range map[string]string{
		"stale-native":  "stale_native_record",
		"stopped-full":  "container_stopped",
		"teardown-full": "teardown_failed",
	} {
		if gotStates[sess] != want {
			t.Fatalf("session %q: expected state %q, got %q (all=%+v)", sess, want, gotStates[sess], issues)
		}
	}

	// 2. Pruning reconcile removes stale-native and stopped-full while preserving teardown-full.
	if _, err := c.Reconcile(ctx, true); err != nil {
		t.Fatalf("Reconcile(true) failed: %v", err)
	}
	after, err := c.readRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := after.Sessions["stale-native"]; ok {
		t.Fatalf("expected stale-native to be pruned")
	}
	if _, ok := after.Sessions["stopped-full"]; ok {
		t.Fatalf("expected stopped-full to be pruned after ForceRemoveContainer")
	}
	if _, ok := after.Sessions["teardown-full"]; !ok {
		t.Fatalf("expected teardown-full (still running) to remain")
	}
}
