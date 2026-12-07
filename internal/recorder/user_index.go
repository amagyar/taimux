package recorder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const maxUserIndexEntries = 500

// UserIndexEntry tracks a recorded run in owner-verified user state so `log` and `replay`
// can locate recordings across working directories after session exit.
type UserIndexEntry struct {
	Namespace     string `json:"namespace"`
	Session       string `json:"session"`
	RunID         string `json:"run_id"`
	RunDir        string `json:"run_dir"`
	CreatedUnixMs int64  `json:"created_unix_ms"`
}

type userRunIndex struct {
	Version int              `json:"version"`
	Entries []UserIndexEntry `json:"entries"`
}

func userStateDir() (string, error) {
	base := strings.TrimSpace(os.Getenv("XDG_STATE_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", fmt.Errorf("resolve user state directory: %w", err)
		}
		base = filepath.Join(home, ".local", "state")
	}
	dir := filepath.Join(base, "taimux")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("user state directory %q must be a real directory", dir)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		if int(stat.Uid) != os.Getuid() {
			return "", fmt.Errorf("user state directory %q is not owned by current user", dir)
		}
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func loadUserRunIndex(dir string) (*userRunIndex, error) {
	path := filepath.Join(dir, "recordings-index.json")
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &userRunIndex{Version: 1}, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("recordings index %q is not a regular file", path)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
		return nil, fmt.Errorf("recordings index %q is not owned by current user", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var idx userRunIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return &userRunIndex{Version: 1}, nil
	}
	if idx.Version == 0 {
		idx.Version = 1
	}
	return &idx, nil
}

// RecordUserRunIndex upserts a recorded run into the owner-verified user-state index,
// pruning entries whose run directories no longer exist and capping total retained entries.
func RecordUserRunIndex(entry UserIndexEntry) error {
	if strings.TrimSpace(entry.RunID) == "" || strings.TrimSpace(entry.RunDir) == "" {
		return fmt.Errorf("invalid user recording index entry")
	}
	dir, err := userStateDir()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	unlock, err := lockRootFile(root, "recordings-index.lock", false, true)
	if err != nil {
		return err
	}
	defer unlock()

	idx, err := loadUserRunIndex(dir)
	if err != nil {
		return err
	}

	entry.Namespace = normalizeNamespace(entry.Namespace)
	if absDir, err := filepath.Abs(entry.RunDir); err == nil {
		entry.RunDir = absDir
	}

	kept := make([]UserIndexEntry, 0, len(idx.Entries)+1)
	for _, existing := range idx.Entries {
		if existing.RunID == entry.RunID {
			continue
		}
		if fi, statErr := os.Stat(existing.RunDir); statErr != nil || !fi.IsDir() {
			continue
		}
		kept = append(kept, existing)
	}
	kept = append(kept, entry)
	sort.SliceStable(kept, func(i, j int) bool {
		return kept[i].CreatedUnixMs < kept[j].CreatedUnixMs
	})
	if len(kept) > maxUserIndexEntries {
		kept = kept[len(kept)-maxUserIndexEntries:]
	}
	idx.Version = 1
	idx.Entries = kept

	payload, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(root, "recordings-index.json", append(payload, '\n'))
}

// LookupUserRunByID resolves a recorded run by run ID from the user-state index.
func LookupUserRunByID(runID string) (*Recorder, error) {
	runID = strings.TrimSpace(runID)
	if !validRunID(runID) {
		return nil, os.ErrNotExist
	}
	dir, err := userStateDir()
	if err != nil {
		return nil, err
	}
	idx, err := loadUserRunIndex(dir)
	if err != nil {
		return nil, err
	}
	for i := len(idx.Entries) - 1; i >= 0; i-- {
		e := idx.Entries[i]
		if e.RunID != runID {
			continue
		}
		rec, openErr := OpenSession(e.RunDir)
		if openErr == nil {
			return rec, nil
		}
	}
	return nil, os.ErrNotExist
}

// LookupUserRunBySession resolves the latest recorded run for (namespace, session)
// from the owner-verified user-state index.
func LookupUserRunBySession(namespace, session string) (*Recorder, error) {
	session = strings.TrimSpace(session)
	if session == "" {
		return nil, os.ErrNotExist
	}
	dir, err := userStateDir()
	if err != nil {
		return nil, err
	}
	idx, err := loadUserRunIndex(dir)
	if err != nil {
		return nil, err
	}
	var best *UserIndexEntry
	for i := range idx.Entries {
		e := &idx.Entries[i]
		if e.Session != session || !namespaceMatches(e.Namespace, namespace) {
			continue
		}
		if best == nil || e.CreatedUnixMs >= best.CreatedUnixMs {
			if fi, err := os.Stat(e.RunDir); err == nil && fi.IsDir() {
				best = e
			}
		}
	}
	if best == nil {
		return nil, os.ErrNotExist
	}
	rec, err := OpenSession(best.RunDir)
	if err != nil {
		return nil, err
	}
	return rec, nil
}

// IsNotFoundError reports whether err indicates a missing recording.
func IsNotFoundError(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}
