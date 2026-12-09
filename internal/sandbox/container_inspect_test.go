package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeEngine(t *testing.T, script string) *EngineAdapter {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-engine")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return NewEngineAdapter("podman", bin, nil)
}

func TestInspectContainerEdgeCases(t *testing.T) {
	ctx := context.Background()

	// Empty container ID.
	if _, err := InspectContainer(ctx, NewEngineAdapter("podman", "/bin/true", nil), "  "); err == nil {
		t.Fatalf("expected error for empty container ID")
	}

	// "no such container" -> Exists=false, err=nil.
	notFound := writeFakeEngine(t, `echo "Error: no such container" >&2; exit 1`)
	info, err := InspectContainer(ctx, notFound, "cid-1")
	if err != nil || info.Exists {
		t.Fatalf("expected Exists=false, err=nil for missing container, got %+v %v", info, err)
	}

	// Unreachable runtime error -> non-nil error.
	unreachable := writeFakeEngine(t, `echo "cannot connect to podman machine" >&2; exit 125`)
	if _, err := InspectContainer(ctx, unreachable, "cid-1"); err == nil || !strings.Contains(err.Error(), "inspect container") {
		t.Fatalf("expected unreachable error, got %v", err)
	}

	// Malformed JSON -> parse error.
	badJSON := writeFakeEngine(t, `echo "not-json"`)
	if _, err := InspectContainer(ctx, badJSON, "cid-1"); err == nil || !strings.Contains(err.Error(), "parse container inspect JSON") {
		t.Fatalf("expected JSON parse error, got %v", err)
	}

	// Empty JSON array -> Exists=false, err=nil.
	emptyArr := writeFakeEngine(t, `echo "[]"`)
	info, err = InspectContainer(ctx, emptyArr, "cid-1")
	if err != nil || info.Exists {
		t.Fatalf("expected Exists=false for empty JSON array, got %+v %v", info, err)
	}
}

func TestForceRemoveContainerAlreadyAbsentAndRunning(t *testing.T) {
	ctx := context.Background()

	if err := ForceRemoveContainer(ctx, NewEngineAdapter("podman", "/bin/true", nil), ""); err == nil {
		t.Fatalf("expected error for empty container ID")
	}

	// Already absent -> succeeds immediately.
	absent := writeFakeEngine(t, `echo "no such object" >&2; exit 1`)
	if err := ForceRemoveContainer(ctx, absent, "cid-absent"); err != nil {
		t.Fatalf("expected nil for already-absent container, got %v", err)
	}

	// Running container -> kill + rm -> inspect confirms absent.
	marker := filepath.Join(t.TempDir(), "removed")
	running := writeFakeEngine(t, `
case "$1" in
  inspect)
    if [ -f "`+marker+`" ]; then
      echo "no such container" >&2
      exit 1
    fi
    echo '[{"Id":"cid-run","Name":"/t","Image":"img","State":{"Running":true,"Status":"running","Pid":42,"ExitCode":0},"Config":{"Labels":{}}}]'
    ;;
  kill)
    exit 0
    ;;
  rm)
    touch "`+marker+`"
    exit 0
    ;;
esac
`)
	if err := ForceRemoveContainer(ctx, running, "cid-run"); err != nil {
		t.Fatalf("expected ForceRemoveContainer to succeed after kill+rm, got %v", err)
	}
}
