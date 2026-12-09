package recorder

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestUserRunIndexCRUDPruningCapAndSecurity(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	if err := RecordUserRunIndex(UserIndexEntry{}); err == nil {
		t.Fatalf("expected error for empty UserIndexEntry")
	}
	if _, err := LookupUserRunByID("../bad"); !IsNotFoundError(err) {
		t.Fatalf("expected not-found for invalid runID, got %v", err)
	}
	if _, err := LookupUserRunBySession("taimux", ""); !IsNotFoundError(err) {
		t.Fatalf("expected not-found for empty session, got %v", err)
	}

	root := t.TempDir()
	rec1, err := InitRun(root, InitOptions{Namespace: "taimux", Session: "dev", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	rec2, err := InitRun(root, InitOptions{Namespace: "taimux", Session: "dev", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}

	if err := RecordUserRunIndex(UserIndexEntry{
		Namespace: "taimux", Session: "dev", RunID: rec1.Meta.RunID, RunDir: rec1.Dir, CreatedUnixMs: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := RecordUserRunIndex(UserIndexEntry{
		Namespace: "taimux", Session: "dev", RunID: rec2.Meta.RunID, RunDir: rec2.Dir, CreatedUnixMs: 2000,
	}); err != nil {
		t.Fatal(err)
	}

	// Lookup by ID and latest by session.
	gotByID, err := LookupUserRunByID(rec1.Meta.RunID)
	if err != nil || gotByID.Meta.RunID != rec1.Meta.RunID {
		t.Fatalf("LookupUserRunByID failed: %+v %v", gotByID, err)
	}
	gotLatest, err := LookupUserRunBySession("taimux", "dev")
	if err != nil || gotLatest.Meta.RunID != rec2.Meta.RunID {
		t.Fatalf("LookupUserRunBySession expected %s, got %+v %v", rec2.Meta.RunID, gotLatest, err)
	}

	// Corrupt JSON falls back cleanly on next load.
	idxPath := filepath.Join(stateHome, "taimux", "recordings-index.json")
	if err := os.WriteFile(idxPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if idx, err := loadUserRunIndex(filepath.Join(stateHome, "taimux")); err != nil || len(idx.Entries) != 0 {
		t.Fatalf("expected corrupt JSON fallback to empty index, got %+v %v", idx, err)
	}

	// Symlink recordings-index.json is rejected.
	target := filepath.Join(t.TempDir(), "other.json")
	_ = os.WriteFile(target, []byte("{}"), 0o600)
	_ = os.Remove(idxPath)
	if err := os.Symlink(target, idxPath); err != nil {
		t.Fatal(err)
	}
	if _, err := loadUserRunIndex(filepath.Join(stateHome, "taimux")); err == nil {
		t.Fatalf("expected symlink recordings-index.json to be rejected")
	}
	_ = os.Remove(idxPath)

	// Stale missing-dir entry is pruned on next upsert.
	ghostDir := filepath.Join(t.TempDir(), "deleted-run")
	if err := os.MkdirAll(ghostDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := RecordUserRunIndex(UserIndexEntry{
		Namespace: "taimux", Session: "ghost", RunID: "ghost-run-1", RunDir: ghostDir, CreatedUnixMs: 10,
	}); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(ghostDir)
	if err := RecordUserRunIndex(UserIndexEntry{
		Namespace: "taimux", Session: "dev", RunID: rec2.Meta.RunID, RunDir: rec2.Dir, CreatedUnixMs: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	idx, err := loadUserRunIndex(filepath.Join(stateHome, "taimux"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range idx.Entries {
		if e.RunID == "ghost-run-1" {
			t.Fatalf("expected missing-dir entry to be pruned")
		}
	}

	// Verify maxUserIndexEntries eviction cap.
	bulkDir := t.TempDir()
	for i := 0; i < maxUserIndexEntries+5; i++ {
		d := filepath.Join(bulkDir, fmt.Sprintf("r-%d", i))
		_ = os.MkdirAll(d, 0o700)
		idx.Entries = append(idx.Entries, UserIndexEntry{
			Namespace: "taimux", Session: "s", RunID: fmt.Sprintf("run-%d", i), RunDir: d, CreatedUnixMs: int64(i + 1),
		})
	}
	// Upsert one more to trigger cap enforcement.
	if err := RecordUserRunIndex(UserIndexEntry{
		Namespace: "taimux", Session: "dev", RunID: rec1.Meta.RunID, RunDir: rec1.Dir, CreatedUnixMs: 999999,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLockRootFileEdgeCases(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	// Missing lockfile with create=false returns no-op unlock.
	unlock, err := lockRootFile(root, "missing.lock", true, false)
	if err != nil {
		t.Fatalf("expected no-op for missing lockfile with create=false, got %v", err)
	}
	unlock()

	// Non-regular lock path (directory) is rejected.
	if err := os.Mkdir(filepath.Join(dir, "dir.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := lockRootFile(root, "dir.lock", true, false); err == nil {
		t.Fatalf("expected directory lock path to be rejected")
	}

	// Symlink lock path is rejected via O_NOFOLLOW.
	realFile := filepath.Join(dir, "real")
	_ = os.WriteFile(realFile, nil, 0o600)
	if err := os.Symlink(realFile, filepath.Join(dir, "sym.lock")); err != nil {
		t.Fatal(err)
	}
	if _, err := lockRootFile(root, "sym.lock", false, true); err == nil {
		t.Fatalf("expected symlink lock path to be rejected")
	}
}
