package recorder

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
)

func TestInitSessionPreservesExistingData(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(marker, []byte("existing data"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"/", "dev", "dev", "parent/child", "../outside"} {
		rec, err := InitSession(root, name, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(marker); err != nil || string(data) != "existing data" {
			t.Fatalf("initializing %q changed existing data: %q, %v", name, data, err)
		}
		if rec.Meta.Session != name {
			t.Fatalf("session metadata = %q, want %q", rec.Meta.Session, name)
		}
		if !validRunID(rec.Meta.RunID) || filepath.Base(rec.Dir) != rec.Meta.RunID || filepath.Base(filepath.Dir(rec.Dir)) != "runs" {
			t.Fatalf("recording path is not an opaque run: %+v", rec)
		}
	}
}

func TestRepeatedAndConcurrentRunsPreserveHistory(t *testing.T) {
	root := t.TempDir()
	first, err := InitSession(root, "dev", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.RecordSnapshot("start", "original recording", nil, 0, nil, config.Default().Screenshot); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(first.Dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	const count = 16
	results := make(chan *Recorder, count)
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for range count {
		wg.Go(func() {
			rec, err := InitSession(root, "dev", 80, 24)
			if err != nil {
				errs <- err
				return
			}
			results <- rec
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	seen := map[string]bool{first.Dir: true}
	for rec := range results {
		if seen[rec.Dir] {
			t.Fatalf("reused run directory: %s", rec.Dir)
		}
		seen[rec.Dir] = true
		for _, name := range []string{"", "frames", "meta.json", "events.jsonl"} {
			info, err := os.Stat(filepath.Join(rec.Dir, name))
			if err != nil || info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("run path %q is not owner-only: %v, %v", name, info, err)
			}
		}
	}
	if len(seen) != count+1 {
		t.Fatalf("created %d unique runs, want %d", len(seen), count+1)
	}
	after, err := os.ReadFile(filepath.Join(first.Dir, "events.jsonl"))
	if err != nil || string(after) != string(before) {
		t.Fatalf("prior history changed: %q, %v", after, err)
	}
	latest, err := FindSession(root, "dev")
	if err != nil {
		t.Fatal(err)
	}
	for dir := range seen {
		rec, err := OpenSession(dir)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := time.Parse(time.RFC3339Nano, rec.Meta.StartedAt)
		b, _ := time.Parse(time.RFC3339Nano, latest.Meta.StartedAt)
		if a.After(b) || (a.Equal(b) && rec.Meta.RunID > latest.Meta.RunID) {
			t.Fatalf("FindSession did not select latest run: %s", latest.Dir)
		}
	}
}

func TestInitSessionRejectsUnsafeManagedPaths(t *testing.T) {
	for _, kind := range []string{"file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			marker := filepath.Join(outside, "keep.txt")
			if err := os.WriteFile(marker, []byte("preserve"), 0o600); err != nil {
				t.Fatal(err)
			}
			var err error
			if kind == "file" {
				err = os.WriteFile(filepath.Join(root, "runs"), []byte("preserve"), 0o600)
			} else {
				err = os.Symlink(outside, filepath.Join(root, "runs"))
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := InitSession(root, "/", 80, 24); err == nil {
				t.Fatal("initialization accepted unsafe runs path")
			}
			if data, err := os.ReadFile(marker); err != nil || string(data) != "preserve" {
				t.Fatalf("outside marker changed: %q, %v", data, err)
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 1 {
				t.Fatalf("initialization wrote outside root: %v, %v", entries, err)
			}
			if kind == "file" {
				if data, err := os.ReadFile(filepath.Join(root, "runs")); err != nil || string(data) != "preserve" {
					t.Fatalf("existing file changed: %q, %v", data, err)
				}
			}
		})
	}
	root := filepath.Join(t.TempDir(), "not-created")
	if _, err := InitSession(root, "  ", 80, 24); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("invalid input created recording root: %v", err)
	}
}

func TestFindSessionIgnoresIncompleteRunsAndReadsLegacy(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "dev")
	if err := os.MkdirAll(filepath.Join(legacy, "frames"), 0o700); err != nil {
		t.Fatal(err)
	}
	meta := []byte(`{"session":"dev","cols":80,"rows":24,"start_unix_ms":1}`)
	for name, data := range map[string][]byte{"meta.json": meta, "events.jsonl": []byte("legacy history\n")} {
		if err := os.WriteFile(filepath.Join(legacy, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	found, err := FindSession(root, "dev")
	if err != nil || filepath.Base(found.Dir) != "dev" {
		t.Fatalf("legacy lookup failed: %+v, %v", found, err)
	}
	if _, err := found.RecordSnapshot("exec", "must not append", nil, 0, nil, config.Default().Screenshot); err == nil {
		t.Fatal("historical recorder accepted writes")
	}
	fresh, err := InitSession(root, "dev", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	// This has parseable metadata but no events/frames: it is not initialized.
	id := strings.Repeat("f", 32)
	partial := filepath.Join(root, "runs", id)
	if err := os.Mkdir(partial, 0o700); err != nil {
		t.Fatal(err)
	}
	broken := fresh.Meta
	broken.RunID, broken.StartedAt = id, time.Now().Add(time.Hour).Format(time.RFC3339Nano)
	data, _ := json.Marshal(broken)
	if err := os.WriteFile(filepath.Join(partial, "meta.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fresh.Dir, filepath.Join(root, "runs", strings.Repeat("a", 32))); err != nil {
		t.Fatal(err)
	}
	found, err = FindSession(root, "dev")
	if err != nil || found.Dir != fresh.Dir {
		t.Fatalf("latest lookup selected incomplete run: %+v, %v", found, err)
	}
	if data, err := os.ReadFile(filepath.Join(legacy, "meta.json")); err != nil || string(data) != string(meta) {
		t.Fatalf("legacy metadata modified: %q, %v", data, err)
	}
	if err := os.Symlink(legacy, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"/", ".", "..", "../dev", "alias", "dev/", "missing"} {
		if _, err := FindSession(root, name); err == nil {
			t.Fatalf("lookup accepted unsafe or missing legacy name %q", name)
		}
	}
}

func TestNamespaceIsolationAndExplicitRunLookup(t *testing.T) {
	root := t.TempDir()
	shot := config.Default().Screenshot
	runA1, err := InitRun(root, InitOptions{
		Namespace:  "ns-alpha",
		SessionID:  "sess-a1",
		Session:    "dev",
		Cols:       80,
		Rows:       24,
		IntervalMs: 100,
		Screenshot: &shot,
	})
	if err != nil {
		t.Fatal(err)
	}
	if runA1.Meta.SchemaVersion != CurrentSchemaVersion || runA1.Meta.Namespace != "ns-alpha" || runA1.Meta.SessionID != "sess-a1" {
		t.Fatalf("unexpected versioned metadata: %+v", runA1.Meta)
	}
	if _, err := runA1.RecordSnapshot("start", "alpha-1", nil, 0, nil, shot); err != nil {
		t.Fatal(err)
	}

	time.Sleep(2 * time.Millisecond)
	runB1, err := InitRun(root, InitOptions{
		Namespace: "ns-beta",
		SessionID: "sess-b1",
		Session:   "dev",
		Cols:      100,
		Rows:      30,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runB1.RecordSnapshot("start", "beta-1", nil, 0, nil, shot); err != nil {
		t.Fatal(err)
	}

	time.Sleep(2 * time.Millisecond)
	runA2, err := InitRun(root, InitOptions{
		Namespace: "ns-alpha",
		SessionID: "sess-a2",
		Session:   "dev",
		Cols:      120,
		Rows:      36,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runA2.RecordSnapshot("start", "alpha-2", nil, 0, nil, shot); err != nil {
		t.Fatal(err)
	}

	// Verify index.json exists and has owner-only permissions.
	idxInfo, err := os.Stat(filepath.Join(root, "index.json"))
	if err != nil || idxInfo.Mode().Perm()&0o077 != 0 {
		t.Fatalf("index.json must exist and be owner-only: %v, %v", idxInfo, err)
	}

	// Namespace-scoped lookup returns distinct latest runs.
	gotA, err := FindSessionInNamespace(root, "ns-alpha", "dev")
	if err != nil || gotA.Meta.RunID != runA2.Meta.RunID {
		t.Fatalf("FindSessionInNamespace(ns-alpha) = %+v, %v; want %s", gotA, err, runA2.Meta.RunID)
	}
	gotB, err := FindSessionInNamespace(root, "ns-beta", "dev")
	if err != nil || gotB.Meta.RunID != runB1.Meta.RunID {
		t.Fatalf("FindSessionInNamespace(ns-beta) = %+v, %v; want %s", gotB, err, runB1.Meta.RunID)
	}

	// Explicit run lookup opens the retained earlier run read-only.
	gotOld, err := FindRun(root, runA1.Meta.RunID)
	if err != nil || gotOld.Meta.RunID != runA1.Meta.RunID {
		t.Fatalf("FindRun(runA1) = %+v, %v", gotOld, err)
	}
	events, err := gotOld.ReadEvents()
	if err != nil || len(events) != 1 || events[0].Summary != "alpha-1" {
		t.Fatalf("unexpected events for earlier run: %+v, %v", events, err)
	}
	if _, err := gotOld.RecordSnapshot("exec", "nope", nil, 0, nil, shot); err == nil {
		t.Fatal("FindRun recorder must be read-only")
	}

	// Invalid run IDs fail without creating files.
	for _, bad := range []string{"", "../etc", "not-hex", strings.Repeat("A", 32), strings.Repeat("0", 31)} {
		if _, err := FindRun(root, bad); err == nil {
			t.Fatalf("FindRun accepted invalid id %q", bad)
		}
	}
}

func TestContainmentRejectsSymlinksAndTraversal(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "secret.png")
	if err := os.WriteFile(secret, []byte("outside-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Symlinked index.json must fail InitRun without writing outside.
	if err := os.Symlink(filepath.Join(outside, "stolen-index.json"), filepath.Join(root, "index.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := InitRun(root, InitOptions{Namespace: "ns", Session: "dev", Cols: 80, Rows: 24}); err == nil {
		t.Fatal("InitRun accepted symlinked index.json")
	}
	if _, err := os.Stat(filepath.Join(outside, "stolen-index.json")); !os.IsNotExist(err) {
		t.Fatalf("InitRun wrote through symlinked index.json: %v", err)
	}
	_ = os.Remove(filepath.Join(root, "index.json"))

	// 2. Valid run with tampered symlinked events.jsonl or frames/ must be rejected.
	rec, err := InitRun(root, InitOptions{Namespace: "ns", Session: "dev", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(rec.Dir, "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(rec.Dir, "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSession(rec.Dir); err == nil {
		t.Fatal("OpenSession accepted symlinked events.jsonl")
	}
	if _, err := rec.ReadEvents(); err == nil {
		t.Fatal("ReadEvents accepted symlinked events.jsonl")
	}
	if _, err := rec.RecordSnapshot("exec", "nope", nil, 0, nil, config.Default().Screenshot); err == nil {
		t.Fatal("RecordSnapshot wrote through symlinked events.jsonl")
	}
	if data, err := os.ReadFile(secret); err != nil || string(data) != "outside-secret" {
		t.Fatalf("outside file modified: %q, %v", data, err)
	}

	// 3. ValidateFrameRelPath rejects traversal, absolute, and non-PNG paths.
	for _, bad := range []string{"", "../secret.png", "frames/../secret.png", "/etc/passwd.png", `frames\000001.png`, "frames/sub/000001.png", "frames/000001.txt", "000001.png"} {
		if _, err := ValidateFrameRelPath(bad); err == nil {
			t.Fatalf("ValidateFrameRelPath accepted %q", bad)
		}
	}
	if got, err := ValidateFrameRelPath("frames/000001.png"); err != nil || got != "frames/000001.png" {
		t.Fatalf("ValidateFrameRelPath rejected valid path: %q, %v", got, err)
	}
}
