package recorder

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDefaultReplayPreservesRecordingAndPriorExports(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		name := "new-run"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			rec, err := InitSession(root, "dev", 80, 24)
			if err != nil {
				t.Fatal(err)
			}
			if legacy {
				dir := filepath.Join(root, "dev")
				if err := os.Rename(rec.Dir, dir); err != nil {
					t.Fatal(err)
				}
				rec.Meta.RunID = ""
				data, err := json.Marshal(rec.Meta)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "meta.json"), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			rec, err = FindSession(root, "dev")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(rec.Dir, "replay.html"), []byte("existing export"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := recordingTree(t, rec.Dir)
			exports := t.TempDir()
			t.Setenv("TMPDIR", exports)
			t.Setenv("TMP", exports)
			t.Setenv("TEMP", exports)
			t.Chdir(rec.Dir)
			first, err := GenerateHTMLReplay(rec, "")
			if err != nil {
				t.Fatal(err)
			}
			firstBytes, err := os.ReadFile(first)
			if err != nil {
				t.Fatal(err)
			}
			if len(firstBytes) == 0 {
				t.Fatal("empty replay export")
			}
			second, err := GenerateHTMLReplay(rec, "")
			if err != nil {
				t.Fatal(err)
			}
			if first == second {
				t.Fatal("default replay reused the previous export")
			}
			for _, path := range []string{first, second} {
				t.Cleanup(func() { _ = os.Remove(path) })
				parent, err := filepath.EvalSymlinks(filepath.Dir(path))
				want, _ := filepath.EvalSymlinks(exports)
				if err != nil || parent != want {
					t.Fatalf("default export is outside temporary export directory: %s, %v", path, err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm()&0o077 != 0 {
					t.Fatalf("export is not owner-only: %v, %v", info, err)
				}
			}
			if after := recordingTree(t, rec.Dir); !reflect.DeepEqual(before, after) {
				t.Fatalf("default replay modified source recording: before=%v after=%v", before, after)
			}
			if data, err := os.ReadFile(first); err != nil || string(data) != string(firstBytes) {
				t.Fatalf("second export modified first export: %v", err)
			}
		})
	}
}

func TestDefaultReplayRejectsTemporaryDirectoryInsideRecording(t *testing.T) {
	rec, err := InitSession(t.TempDir(), "dev", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", rec.Dir)
	t.Setenv("TMP", rec.Dir)
	t.Setenv("TEMP", rec.Dir)
	before := recordingTree(t, rec.Dir)
	if _, err := GenerateHTMLReplay(rec, ""); err == nil {
		t.Fatal("default export accepted a temporary directory inside the recording")
	}
	if after := recordingTree(t, rec.Dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("failed default export changed recording: before=%v after=%v", before, after)
	}
}

func recordingTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[rel] = "directory"
			return nil
		}
		data, err := os.ReadFile(path)
		files[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
