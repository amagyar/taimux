package recorder

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/adev/taimux/internal/config"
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
