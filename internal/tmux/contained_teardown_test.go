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

func TestLiveDaemonInclusiveTeardownAndMixedNamespaceKillAll(t *testing.T) {
	policy := requireLiveContainedImage(t)
	workDirA, err := os.MkdirTemp("/tmp", "tmx-td-a-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDirA) })
	workDirB, err := os.MkdirTemp("/tmp", "tmx-td-b-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workDirB) })

	nsA := fmt.Sprintf("taimux-td-a-%d", time.Now().UnixNano())
	nsB := nsA + "-b"
	clientA, err := NewClient("", nsA)
	if err != nil {
		t.Fatal(err)
	}
	clientB, err := NewClient("", nsB)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	t.Cleanup(func() {
		_ = clientA.KillAll(context.Background())
		_ = clientB.KillAll(context.Background())
	})

	// 1. Start a mixed namespace A: one native session + one full-containment session.
	if _, err := clientA.Start(ctx, StartOptions{Name: "native-a", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatalf("start native-a failed: %v", err)
	}
	policyA := policy
	policyA.WorkDir = workDirA
	fullA, err := clientA.Start(ctx, StartOptions{Name: "full-a", WorkDir: workDirA, SandboxPolicy: policyA})
	if err != nil {
		t.Fatalf("start full-a failed: %v", err)
	}

	// Start a sibling full-containment session in namespace B.
	policyB := policy
	policyB.WorkDir = workDirB
	if _, err := clientB.Start(ctx, StartOptions{Name: "full-b", WorkDir: workDirB, SandboxPolicy: policyB}); err != nil {
		t.Fatalf("start full-b failed: %v", err)
	}

	// Capture container ID of full-a from registry before killing.
	regA, err := clientA.readRegistry()
	if err != nil {
		t.Fatal(err)
	}
	cidA := regA.Sessions["full-a"].Runtime.ContainerID

	// 2. Spawn a double-fork + setsid() + closed-stdio daemon inside full-a that writes
	// a heartbeat file to /workspace/heartbeat.txt every 50ms.
	daemonCmd := `python3 -c '
import os, sys, time
if os.fork() > 0:
    os._exit(0)
os.setsid()
if os.fork() > 0:
    os._exit(0)
for fd in (0, 1, 2):
    try:
        os.close(fd)
    except OSError:
        pass
i = 0
while True:
    i += 1
    with open("/workspace/heartbeat.txt", "w") as f:
        f.write(str(i))
    time.sleep(0.05)
'`
	res, err := clientA.ExecContained(ctx, ExecOptions{
		Session: "full-a",
		Command: daemonCmd,
		Timeout: 10 * time.Second,
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("failed to launch double-fork setsid daemon: err=%v res=%+v", err, res)
	}

	// Verify daemon heartbeat is actively incrementing on the host.
	hbPath := filepath.Join(workDirA, "heartbeat.txt")
	var firstHB string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, rErr := os.ReadFile(hbPath); rErr == nil && strings.TrimSpace(string(b)) != "" {
			firstHB = strings.TrimSpace(string(b))
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if firstHB == "" {
		t.Fatalf("daemon did not write heartbeat file")
	}

	// 3. Freeze tmux server inside container (SIGSTOP) so tmux is completely unresponsive!
	adapter := sandbox.NewEngineAdapter(sandbox.EnginePodman, "", nil)
	_, _, _ = adapter.Run(ctx, "exec", cidA, "/bin/sh", "-c", "pkill -STOP tmux || true")

	// 4. Namespace KillAll on A must tear down BOTH native-a and full-a (without needing responsive tmux!),
	// kill the setsid daemon, and leave full-b in namespace B untouched!
	if err := clientA.KillAll(ctx); err != nil {
		t.Fatalf("KillAll on mixed namespace A failed: %v", err)
	}

	// Verify container cidA is confirmed absent.
	inspA, err := sandbox.InspectContainer(ctx, adapter, cidA)
	if err != nil || inspA.Exists {
		t.Fatalf("expected container %s to be absent after KillAll, got %+v err=%v", cidA, inspA, err)
	}

	// Verify daemon heartbeat stopped incrementing!
	hbAfterKill, _ := os.ReadFile(hbPath)
	time.Sleep(300 * time.Millisecond)
	hbLater, _ := os.ReadFile(hbPath)
	if string(hbAfterKill) != string(hbLater) {
		t.Fatalf("double-fork setsid daemon kept running after container teardown: %q -> %q", string(hbAfterKill), string(hbLater))
	}

	// Verify sibling namespace B is completely untouched!
	listB, err := clientB.List(ctx)
	if err != nil || len(listB) != 1 || listB[0].Name != "full-b" {
		t.Fatalf("KillAll on namespace A affected sibling namespace B: %+v err=%v", listB, err)
	}

	// 5. Repeating confirmed EmergencyKill is idempotent and cannot touch a replacement session!
	if _, err := clientA.Start(ctx, StartOptions{Name: "full-a", WorkDir: workDirA, SandboxPolicy: policyA}); err != nil {
		t.Fatalf("start replacement full-a failed: %v", err)
	}
	// Stale emergency kill targeting the OLD session ID must fail (identity mismatch) and NOT kill replacement!
	if err := clientA.EmergencyKill(ctx, "full-a", fullA.ID, "container:podman:"+cidA); err == nil {
		t.Fatalf("stale EmergencyKill unexpectedly succeeded against replacement session")
	}
	if !clientA.HasSession(ctx, "full-a") {
		t.Fatalf("stale EmergencyKill killed the replacement session!")
	}
	// Repeating confirmed EmergencyKill for an absent session name with confirmed-absent container succeeds idempotently.
	if err := clientA.EmergencyKill(ctx, "gone-session", fullA.ID, "container:podman:"+cidA); err != nil {
		t.Fatalf("idempotent EmergencyKill for confirmed-absent container failed: %v", err)
	}
}

func TestReconcileDiagnosticsAndRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "safe")
	c := &Client{Socket: "reconcile-test", stateDirectory: dir}

	makeRec := func(name, id, cid, own string) sessionRecord {
		return sessionRecord{
			ID:               id,
			Name:             name,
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
				EngineContext:  "podman:vm-1",
				ContainerID:    cid,
				OwnershipLabel: own,
				ImageID:        "sha256:img1",
				SocketPath:     sandbox.ContainerSocketPath,
			},
		}
	}

	r := registry{
		Version:   registryVersionCurrent,
		Namespace: c.Socket,
		Sessions: map[string]sessionRecord{
			"s-unreach":    makeRec("s-unreach", "id-1", "cid-1", "own-1"),
			"s-ctx":        makeRec("s-ctx", "id-2", "cid-2", "own-2"),
			"s-contradict": makeRec("s-contradict", "id-3", "cid-3", "own-3"),
			"s-absent":     makeRec("s-absent", "id-4", "cid-4", "own-4"),
		},
	}
	if err := c.writeRegistry(r); err != nil {
		t.Fatal(err)
	}

	c.containerInspector = func(_ context.Context, rt *containerRuntime) (containerInspection, error) {
		switch rt.ContainerID {
		case "cid-1":
			return containerInspection{}, fmt.Errorf("podman VM unavailable")
		case "cid-2":
			return containerInspection{Exists: true, Running: true, ContainerID: "cid-2", EngineContext: "podman:vm-2"}, nil
		case "cid-3":
			return containerInspection{Exists: true, Running: true, ContainerID: "cid-3", EngineContext: "podman:vm-1", Labels: map[string]string{"taimux.session_id": "other"}}, nil
		case "cid-4":
			return containerInspection{Exists: false, EngineContext: "podman:vm-1"}, nil
		default:
			return containerInspection{}, nil
		}
	}

	issues, err := c.Reconcile(context.Background(), true)
	if err != nil {
		t.Fatalf("Reconcile failed: %v", err)
	}
	bySession := map[string]ReconcileIssue{}
	for _, iss := range issues {
		bySession[iss.Session] = iss
	}
	if bySession["s-unreach"].State != "runtime_unreachable" {
		t.Fatalf("expected runtime_unreachable for s-unreach, got %+v", bySession["s-unreach"])
	}
	if bySession["s-ctx"].State != "context_mismatch" {
		t.Fatalf("expected context_mismatch for s-ctx, got %+v", bySession["s-ctx"])
	}
	if bySession["s-contradict"].State != "ownership_contradiction" {
		t.Fatalf("expected ownership_contradiction for s-contradict, got %+v", bySession["s-contradict"])
	}
	if bySession["s-absent"].State != "container_absent" {
		t.Fatalf("expected container_absent for s-absent, got %+v", bySession["s-absent"])
	}

	// Verify unreachable, context_mismatch, and contradiction records were RETAINED,
	// while confirmed-absent s-absent was pruned.
	rAfter, err := c.readRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{"s-unreach", "s-ctx", "s-contradict"} {
		if _, ok := rAfter.Sessions[keep]; !ok {
			t.Fatalf("expected %q to be retained during reconcile, but it was pruned", keep)
		}
	}
	if _, ok := rAfter.Sessions["s-absent"]; ok {
		t.Fatalf("expected confirmed-absent s-absent to be pruned")
	}
}
