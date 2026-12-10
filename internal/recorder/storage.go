package recorder

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/amagyar/taimux/internal/config"
)

const (
	// CurrentSchemaVersion is the metadata/index schema version for reliable runs.
	CurrentSchemaVersion = 2
	defaultNamespace     = "default"
)

// InitOptions configures a newly allocated recording run.
type InitOptions struct {
	Namespace  string
	SessionID  string
	Session    string
	Cols       int
	Rows       int
	IntervalMs int
	Screenshot *config.ScreenshotConfig
}

// RunIndexEntry records the latest run for a (namespace, session) pair.
type RunIndexEntry struct {
	RunID       string `json:"run_id"`
	SessionID   string `json:"session_id,omitempty"`
	Namespace   string `json:"namespace"`
	Session     string `json:"session"`
	StartedAt   string `json:"started_at"`
	StartUnixMs int64  `json:"start_unix_ms"`
}

// RunIndex stores the atomic namespace/session -> latest run mapping in index.json.
type RunIndex struct {
	SchemaVersion int                                 `json:"schema_version"`
	Latest        map[string]map[string]RunIndexEntry `json:"latest"`
}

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

func normalizeNamespace(ns string) string {
	ns = strings.TrimSpace(ns)
	if ns == "" {
		return defaultNamespace
	}
	return ns
}

// InitSession allocates a fresh run under outputDir. Existing data is never
// removed or reused. Callers must use the returned Dir for subsequent writes.
func InitSession(outputDir, session string, cols, rows int) (*Recorder, error) {
	return InitRun(outputDir, InitOptions{
		Session: session,
		Cols:    cols,
		Rows:    rows,
	})
}

// InitRun allocates a fresh versioned run under outputDir with namespace, session ID,
// and resolved sampler/screenshot settings, and atomically updates index.json.
func InitRun(outputDir string, opts InitOptions) (*Recorder, error) {
	if strings.TrimSpace(opts.Session) == "" {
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
	runs, err := openDirNoFollow(root, "runs")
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
	run, err := openDirNoFollow(runs, runID)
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
	if err := writeExclusive(run, "run.lock", nil); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	ns := normalizeNamespace(opts.Namespace)
	var shotCopy *config.ScreenshotConfig
	if opts.Screenshot != nil {
		c := *opts.Screenshot
		shotCopy = &c
	}
	meta := SessionMeta{
		SchemaVersion: CurrentSchemaVersion,
		RunID:         runID,
		Namespace:     ns,
		SessionID:     opts.SessionID,
		Session:       opts.Session,
		Cols:          opts.Cols,
		Rows:          opts.Rows,
		StartedAt:     now.Format(time.RFC3339Nano),
		StartUnixMs:   now.UnixMilli(),
		IntervalMs:    opts.IntervalMs,
		Screenshot:    shotCopy,
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, err
	}
	// Metadata is the initialization marker. Failed runs are retained and ignored.
	if err := writeExclusive(run, "meta.json", data); err != nil {
		return nil, err
	}
	_ = syncDir(run)
	_ = syncDir(runs)

	if err := updateRunIndex(root, RunIndexEntry{
		RunID:       runID,
		SessionID:   opts.SessionID,
		Namespace:   ns,
		Session:     opts.Session,
		StartedAt:   meta.StartedAt,
		StartUnixMs: meta.StartUnixMs,
	}); err != nil {
		return nil, fmt.Errorf("update recording index: %w", err)
	}

	return &Recorder{Dir: filepath.Join(outputDir, "runs", runID), Meta: meta}, nil
}

// CleanupPartialRun removes ONLY the specified newly allocated run directory under outputDir
// (e.g., when transactional session start fails). It never touches sibling or prior runs.
func CleanupPartialRun(outputDir, runID string) error {
	if !validRunID(runID) {
		return fmt.Errorf("invalid run id %q", runID)
	}
	outputDir, err := canonicalRoot(outputDir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return err
	}
	defer root.Close()

	// Remove from index if it points to this runID.
	if unlock, err := lockRootFile(root, "index.lock", false, true); err == nil {
		idx, err := readRunIndexUnlocked(root)
		if err == nil && idx != nil {
			changed := false
			for ns, sessions := range idx.Latest {
				for sess, entry := range sessions {
					if entry.RunID == runID {
						delete(sessions, sess)
						changed = true
					}
				}
				if len(sessions) == 0 {
					delete(idx.Latest, ns)
				}
			}
			if changed {
				if encoded, err := json.MarshalIndent(idx, "", "  "); err == nil {
					_ = writeFileAtomic(root, "index.json", encoded)
				}
			}
		}
		unlock()
	}

	runs, err := openDirNoFollow(root, "runs")
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer runs.Close()
	run, err := openDirNoFollow(runs, runID)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	// Remove known files/subdirs inside the newly allocated run without following symlinks.
	removeRunContents(run)
	run.Close()
	return runs.Remove(runID)
}

func removeRunContents(dir *os.Root) {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		info, err := dir.Lstat(name)
		if err != nil {
			continue
		}
		if info.IsDir() {
			if sub, err := openDirNoFollow(dir, name); err == nil {
				removeRunContents(sub)
				sub.Close()
			}
		}
		_ = dir.Remove(name)
	}
}

func updateRunIndex(root *os.Root, entry RunIndexEntry) error {
	unlock, err := lockRootFile(root, "index.lock", false, true)
	if err != nil {
		return err
	}
	defer unlock()

	idx, err := readRunIndexUnlocked(root)
	if err != nil {
		// Rebuild empty index if missing; reject symlink/non-regular index.json.
		if !os.IsNotExist(err) {
			return err
		}
		idx = &RunIndex{
			SchemaVersion: CurrentSchemaVersion,
			Latest:        make(map[string]map[string]RunIndexEntry),
		}
	}
	if idx.Latest == nil {
		idx.Latest = make(map[string]map[string]RunIndexEntry)
	}
	idx.SchemaVersion = CurrentSchemaVersion
	nsMap := idx.Latest[entry.Namespace]
	if nsMap == nil {
		nsMap = make(map[string]RunIndexEntry)
		idx.Latest[entry.Namespace] = nsMap
	}
	if existing, ok := nsMap[entry.Session]; ok {
		a, errA := time.Parse(time.RFC3339Nano, entry.StartedAt)
		b, errB := time.Parse(time.RFC3339Nano, existing.StartedAt)
		if errA == nil && errB == nil {
			if a.Before(b) || (a.Equal(b) && entry.RunID <= existing.RunID) {
				return nil
			}
		}
	}
	nsMap[entry.Session] = entry
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(root, "index.json", data)
}

func readRunIndexUnlocked(root *os.Root) (*RunIndex, error) {
	data, err := readFileNoFollow(root, "index.json")
	if err != nil {
		return nil, err
	}
	var idx RunIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("parse recording index.json: %w", err)
	}
	return &idx, nil
}

// FindSession opens the latest initialized recording by name for historical
// inspection across any namespace. Safe legacy directories remain readable
// but are never reused.
func FindSession(outputDir, session string) (*Recorder, error) {
	return FindSessionInNamespace(outputDir, "", session)
}

// FindSessionInNamespace opens the latest initialized recording by namespace and
// session name for historical inspection. When namespace is empty, matches any
// namespace. Safe legacy directories remain readable but are never reused.
func FindSessionInNamespace(outputDir, namespace, session string) (*Recorder, error) {
	outputDir, err := canonicalRoot(outputDir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	// 1. Consult atomic index.json first when a namespace is specified (or default).
	if rec := lookupFromIndex(root, outputDir, namespace, session); rec != nil {
		return rec, nil
	}

	// 2. Scan runs/ safely to find the latest initialized run matching namespace & session.
	var latest *Recorder
	var latestTime time.Time
	runs, err := openDirNoFollow(root, "runs")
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
			run, err := openDirNoFollow(runs, id)
			if err != nil {
				continue
			}
			meta, err := readMeta(run)
			run.Close()
			if err != nil || meta.RunID != id || meta.Session != session {
				continue
			}
			if !namespaceMatches(meta.Namespace, namespace) {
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

	// 3. Validated read-only legacy fallback (<output_dir>/<session>).
	if isSafeLegacyName(session) {
		legacy, err := openDirNoFollow(root, session)
		if err == nil {
			defer legacy.Close()
			meta, err := readMeta(legacy)
			if err == nil && meta.Session == session && namespaceMatches(meta.Namespace, namespace) {
				return &Recorder{Dir: filepath.Join(outputDir, session), Meta: meta, readOnly: true}, nil
			}
		}
	}
	return nil, fmt.Errorf("no recording for session %q: %w", session, os.ErrNotExist)
}

func lookupFromIndex(root *os.Root, outputDir, namespace, session string) *Recorder {
	unlock, err := lockRootFile(root, "index.lock", true, false)
	if err != nil {
		return nil
	}
	idx, err := readRunIndexUnlocked(root)
	unlock()
	if err != nil || idx == nil || len(idx.Latest) == 0 {
		return nil
	}

	var candidate *RunIndexEntry
	var candidateTime time.Time
	consider := func(entry RunIndexEntry) {
		if !validRunID(entry.RunID) || entry.Session != session {
			return
		}
		t, err := time.Parse(time.RFC3339Nano, entry.StartedAt)
		if err != nil {
			return
		}
		if candidate == nil || t.After(candidateTime) || (t.Equal(candidateTime) && entry.RunID > candidate.RunID) {
			c := entry
			candidate = &c
			candidateTime = t
		}
	}

	if strings.TrimSpace(namespace) != "" {
		ns := normalizeNamespace(namespace)
		if nsMap, ok := idx.Latest[ns]; ok {
			if entry, ok := nsMap[session]; ok {
				consider(entry)
			}
		}
	} else {
		for _, nsMap := range idx.Latest {
			if entry, ok := nsMap[session]; ok {
				consider(entry)
			}
		}
	}
	if candidate == nil {
		return nil
	}
	runs, err := openDirNoFollow(root, "runs")
	if err != nil {
		return nil
	}
	defer runs.Close()
	run, err := openDirNoFollow(runs, candidate.RunID)
	if err != nil {
		return nil
	}
	defer run.Close()
	meta, err := readMeta(run)
	if err != nil || meta.RunID != candidate.RunID || meta.Session != session || !namespaceMatches(meta.Namespace, namespace) {
		return nil
	}
	return &Recorder{Dir: filepath.Join(outputDir, "runs", candidate.RunID), Meta: meta, readOnly: true}
}

// FindRun opens a specific historical recording run by its opaque run ID (read-only).
func FindRun(outputDir, runID string) (*Recorder, error) {
	if !validRunID(runID) {
		return nil, fmt.Errorf("invalid recording run ID %q", runID)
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

	runs, err := openDirNoFollow(root, "runs")
	if err != nil {
		return nil, fmt.Errorf("open runs directory: %w", err)
	}
	defer runs.Close()

	run, err := openDirNoFollow(runs, runID)
	if err != nil {
		return nil, fmt.Errorf("recording run %q not found: %w", runID, err)
	}
	defer run.Close()

	meta, err := readMeta(run)
	if err != nil {
		return nil, fmt.Errorf("read metadata for run %q: %w", runID, err)
	}
	if meta.RunID != runID {
		return nil, fmt.Errorf("recording run %q metadata mismatch (got %q)", runID, meta.RunID)
	}
	return &Recorder{Dir: filepath.Join(outputDir, "runs", runID), Meta: meta, readOnly: true}, nil
}

func namespaceMatches(metaNS, queryNS string) bool {
	if strings.TrimSpace(queryNS) == "" {
		return true
	}
	if strings.TrimSpace(metaNS) == "" {
		// Pre-version-2 runs and legacy recordings have no namespace recorded.
		return true
	}
	return normalizeNamespace(metaNS) == normalizeNamespace(queryNS)
}

func isSafeLegacyName(session string) bool {
	return session != "" &&
		session != "." &&
		session != ".." &&
		session != "runs" &&
		session != "index.json" &&
		session != "index.lock" &&
		filepath.IsLocal(session) &&
		!strings.ContainsAny(session, `/\`) &&
		!strings.ContainsRune(session, 0)
}

// ValidateFrameRelPath validates that rel is a safe managed relative frame path
// inside the run's frames/ directory (e.g., "frames/000001.png").
func ValidateFrameRelPath(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) || strings.Contains(rel, `\`) {
		return "", fmt.Errorf("invalid frame path %q", rel)
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("frame path must be relative: %q", rel)
	}
	parts := strings.Split(rel, "/")
	if len(parts) != 2 || parts[0] != "frames" {
		return "", fmt.Errorf("frame path must reside directly under frames/: %q", rel)
	}
	base := parts[1]
	if base == "" || base == "." || base == ".." || !filepath.IsLocal(base) || !strings.HasSuffix(strings.ToLower(base), ".png") {
		return "", fmt.Errorf("invalid frame filename %q", rel)
	}
	return "frames/" + base, nil
}

func canonicalRoot(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// openDirNoFollow opens a child directory without following symlinks and
// verifies via device/inode equality that the resulting os.Root matches the
// non-symlink directory handle, closing TOCTOU symlink-swap windows.
func openDirNoFollow(root *os.Root, name string) (*os.Root, error) {
	probe, err := root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, err
		}
		return nil, fmt.Errorf("recording path %q must be a directory, not a symlink or file: %w", name, err)
	}
	probeInfo, statErr := probe.Stat()
	_ = probe.Close()
	if statErr != nil {
		return nil, statErr
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	subInfo, err := sub.Lstat(".")
	if err != nil {
		_ = sub.Close()
		return nil, err
	}
	if !os.SameFile(probeInfo, subInfo) {
		_ = sub.Close()
		return nil, fmt.Errorf("recording directory %q changed concurrently during open", name)
	}
	return sub, nil
}

func readFileNoFollow(root *os.Root, rel string) ([]byte, error) {
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("recording file %q must be a regular file", rel)
	}
	return io.ReadAll(f)
}

func writeExclusive(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	var syncErr error
	if writeErr == nil {
		syncErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func writeFileAtomic(root *os.Root, name string, data []byte) error {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmpName := fmt.Sprintf(".tmp-%s-%s", filepath.Base(name), hex.EncodeToString(nonce[:]))
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	var syncErr error
	if writeErr == nil {
		syncErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		_ = root.Remove(tmpName)
		return writeErr
	}
	if syncErr != nil {
		_ = root.Remove(tmpName)
		return syncErr
	}
	if closeErr != nil {
		_ = root.Remove(tmpName)
		return closeErr
	}
	// Reject if target is an existing symlink before rename? Rename replaces symlink atomically
	// without following it, which is safe, OR we can reject if target is a symlink so tampered roots fail loudly.
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		_ = root.Remove(tmpName)
		return fmt.Errorf("recording target %q must be a regular file", name)
	}
	if err := root.Rename(tmpName, name); err != nil {
		_ = root.Remove(tmpName)
		return err
	}
	_ = syncDir(root)
	return nil
}

func syncDir(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func readMeta(root *os.Root) (SessionMeta, error) {
	var meta SessionMeta
	for _, name := range []string{"meta.json", "events.jsonl"} {
		f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return meta, err
		}
		info, statErr := f.Stat()
		_ = f.Close()
		if statErr != nil {
			return meta, statErr
		}
		if !info.Mode().IsRegular() {
			return meta, fmt.Errorf("recording %s must be a regular file", name)
		}
	}
	framesDir, err := openDirNoFollow(root, "frames")
	if err != nil {
		return meta, fmt.Errorf("recording frames must be a directory: %w", err)
	}
	_ = framesDir.Close()

	data, err := readFileNoFollow(root, "meta.json")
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
