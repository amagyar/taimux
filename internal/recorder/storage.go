package recorder

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ResolveOutputDir resolves only the configured root, never a session name.
func ResolveOutputDir(baseDir, workDir string) string {
	out := strings.TrimSpace(baseDir)
	if out == "" {
		out = ".taimux/recordings"
	}
	if !filepath.IsAbs(out) && workDir != "" {
		out = filepath.Join(workDir, out)
	}
	return out
}

// InitSession allocates a fresh run under outputDir. Existing data is never
// removed or reused. Callers must use the returned Dir for subsequent writes.
func InitSession(outputDir, session string, cols, rows int) (*Recorder, error) {
	if strings.TrimSpace(session) == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return nil, fmt.Errorf("create recording root: %w", err)
	}
	outputDir, err := canonicalRoot(outputDir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Mkdir("runs", 0o700); err != nil && !os.IsExist(err) {
		return nil, fmt.Errorf("create recording runs directory: %w", err)
	}
	runs, err := openDirectory(root, "runs")
	if err != nil {
		return nil, err
	}
	defer runs.Close()

	var runID string
	for {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil, err
		}
		runID = hex.EncodeToString(id[:])
		if err := runs.Mkdir(runID, 0o700); os.IsExist(err) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("allocate recording run: %w", err)
		}
		break
	}
	run, err := openDirectory(runs, runID)
	if err != nil {
		return nil, err
	}
	defer run.Close()
	if err := run.Mkdir("frames", 0o700); err != nil {
		return nil, err
	}
	if err := writeExclusive(run, "events.jsonl", nil); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	meta := SessionMeta{
		RunID: runID, Session: session, Cols: cols, Rows: rows,
		StartedAt: now.Format(time.RFC3339Nano), StartUnixMs: now.UnixMilli(),
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, err
	}
	// Metadata is the initialization marker. Failed runs are retained and ignored.
	if err := writeExclusive(run, "meta.json", data); err != nil {
		return nil, err
	}
	return &Recorder{Dir: filepath.Join(outputDir, "runs", runID), Meta: meta}, nil
}

// FindSession opens the latest initialized recording by name for historical
// inspection. Safe legacy directories remain readable but are never reused.
func FindSession(outputDir, session string) (*Recorder, error) {
	outputDir, err := canonicalRoot(outputDir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var latest *Recorder
	var latestTime time.Time
	runs, err := openDirectory(root, "runs")
	if err == nil {
		defer runs.Close()
		entries, err := fs.ReadDir(runs.FS(), ".")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			id := entry.Name()
			if !entry.IsDir() || !validRunID(id) {
				continue
			}
			run, err := openDirectory(runs, id)
			if err != nil {
				continue
			}
			meta, err := readMeta(run)
			run.Close()
			if err != nil || meta.RunID != id || meta.Session != session {
				continue
			}
			started, err := time.Parse(time.RFC3339Nano, meta.StartedAt)
			if err != nil {
				continue
			}
			if latest == nil || started.After(latestTime) || (started.Equal(latestTime) && id > latest.Meta.RunID) {
				latestTime = started
				latest = &Recorder{Dir: filepath.Join(outputDir, "runs", id), Meta: meta, readOnly: true}
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if latest != nil {
		return latest, nil
	}
	if session != "" && session != "." && session != ".." && filepath.IsLocal(session) && !strings.ContainsAny(session, `/\`) {
		legacy, err := openDirectory(root, session)
		if err == nil {
			defer legacy.Close()
			meta, err := readMeta(legacy)
			if err == nil && meta.Session == session {
				return &Recorder{Dir: filepath.Join(outputDir, session), Meta: meta, readOnly: true}, nil
			}
		}
	}
	return nil, fmt.Errorf("no recording for session %q: %w", session, os.ErrNotExist)
}

func canonicalRoot(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func openDirectory(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("recording path %q must be a directory, not a symlink or file", name)
	}
	return root.OpenRoot(name)
}

func writeExclusive(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func readMeta(root *os.Root) (SessionMeta, error) {
	var meta SessionMeta
	for _, name := range []string{"meta.json", "events.jsonl"} {
		info, err := root.Lstat(name)
		if err != nil {
			return meta, err
		}
		if !info.Mode().IsRegular() {
			return meta, fmt.Errorf("recording %s must be a regular file", name)
		}
	}
	info, err := root.Lstat("frames")
	if err != nil {
		return meta, err
	}
	if !info.IsDir() {
		return meta, fmt.Errorf("recording frames must be a directory")
	}
	data, err := root.ReadFile("meta.json")
	if err != nil {
		return meta, err
	}
	err = json.Unmarshal(data, &meta)
	return meta, err
}

func validRunID(id string) bool {
	if len(id) != 32 || id != strings.ToLower(id) {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}
