package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type trustStore struct {
	Version int      `json:"version"`
	Dirs    []string `json:"dirs"`
}

// TrustStorePath returns the user-scoped trusted directory store path:
// $XDG_CONFIG_HOME/taimux/trusted.json or ~/.config/taimux/trusted.json.
func TrustStorePath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "taimux", "trusted.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("resolve trust store path: %w", err)
	}
	return filepath.Join(home, ".config", "taimux", "trusted.json"), nil
}

// CanonicalizeDir resolves dir to an absolute, symlink-resolved, cleaned path.
func CanonicalizeDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = wd
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	// If the leaf doesn't exist yet (e.g. revoking a deleted dir), try resolving its parent.
	parent := filepath.Dir(abs)
	if resolvedParent, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Clean(filepath.Join(resolvedParent, filepath.Base(abs))), nil
	}
	return filepath.Clean(abs), nil
}

func readTrustStore(path string) (trustStore, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return trustStore{Version: 1}, nil
		}
		return trustStore{}, err
	}
	var st trustStore
	if err := json.Unmarshal(data, &st); err != nil {
		return trustStore{}, fmt.Errorf("parse trust store %s: %w", path, err)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	return st, nil
}

func writeTrustStore(path string, st trustStore) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sort.Strings(st.Dirs)
	st.Version = 1
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".trusted-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, path)
}

// TrustDir adds dir (canonicalized) to the user's trust store.
func TrustDir(dir string) (string, error) {
	canon, err := CanonicalizeDir(dir)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(canon)
	if err != nil {
		return "", fmt.Errorf("trust directory %q: %w", canon, err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("trust target %q is not a directory", canon)
	}
	path, err := TrustStorePath()
	if err != nil {
		return "", err
	}
	st, err := readTrustStore(path)
	if err != nil {
		return "", err
	}
	for _, existing := range st.Dirs {
		if existing == canon {
			return canon, nil
		}
	}
	st.Dirs = append(st.Dirs, canon)
	if err := writeTrustStore(path, st); err != nil {
		return "", err
	}
	return canon, nil
}

// RevokeTrustDir removes dir (canonicalized) from the user's trust store.
func RevokeTrustDir(dir string) (string, bool, error) {
	canon, err := CanonicalizeDir(dir)
	if err != nil {
		return "", false, err
	}
	path, err := TrustStorePath()
	if err != nil {
		return "", false, err
	}
	st, err := readTrustStore(path)
	if err != nil {
		return "", false, err
	}
	kept := make([]string, 0, len(st.Dirs))
	removed := false
	for _, existing := range st.Dirs {
		if existing == canon {
			removed = true
			continue
		}
		kept = append(kept, existing)
	}
	if !removed {
		return canon, false, nil
	}
	st.Dirs = kept
	if err := writeTrustStore(path, st); err != nil {
		return "", false, err
	}
	return canon, true, nil
}

// IsDirTrusted reports whether dir (canonicalized) is explicitly trusted.
func IsDirTrusted(dir string) (bool, error) {
	canon, err := CanonicalizeDir(dir)
	if err != nil {
		return false, err
	}
	path, err := TrustStorePath()
	if err != nil {
		return false, err
	}
	st, err := readTrustStore(path)
	if err != nil {
		return false, err
	}
	for _, existing := range st.Dirs {
		if existing == canon {
			return true, nil
		}
	}
	return false, nil
}

// ListTrustedDirs returns all canonical trusted directory paths sorted lexicographically.
func ListTrustedDirs() ([]string, error) {
	path, err := TrustStorePath()
	if err != nil {
		return nil, err
	}
	st, err := readTrustStore(path)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(st.Dirs))
	copy(out, st.Dirs)
	sort.Strings(out)
	return out, nil
}
