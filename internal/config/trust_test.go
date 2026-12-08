package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTrustStoreAddCheckRevokeListAndSymlinkCanonicalization(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	root := t.TempDir()
	realDir := filepath.Join(root, "repo")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "repo-link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}

	// Initially untrusted.
	trusted, err := IsDirTrusted(realDir)
	if err != nil || trusted {
		t.Fatalf("expected untrusted initially, got trusted=%v err=%v", trusted, err)
	}

	// Trust via symlink -> canonicalized to realDir.
	canon, err := TrustDir(linkDir)
	if err != nil {
		t.Fatalf("TrustDir failed: %v", err)
	}
	wantCanon, _ := filepath.EvalSymlinks(realDir)
	if canon != wantCanon {
		t.Fatalf("expected canonical path %q, got %q", wantCanon, canon)
	}

	// Both realDir and linkDir check as trusted.
	for _, probe := range []string{realDir, linkDir} {
		ok, err := IsDirTrusted(probe)
		if err != nil || !ok {
			t.Fatalf("expected %q to be trusted, got ok=%v err=%v", probe, ok, err)
		}
	}

	// Verify 0600 permissions on trusted.json.
	storePath, err := TrustStorePath()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected trusted.json mode 0600, got %o", fi.Mode().Perm())
	}

	// List contains canonical dir once (idempotent re-trust).
	if _, err := TrustDir(realDir); err != nil {
		t.Fatal(err)
	}
	dirs, err := ListTrustedDirs()
	if err != nil || len(dirs) != 1 || dirs[0] != wantCanon {
		t.Fatalf("unexpected ListTrustedDirs: %v err=%v", dirs, err)
	}

	// Revoke via symlink removes it.
	revokedPath, removed, err := RevokeTrustDir(linkDir)
	if err != nil || !removed || revokedPath != wantCanon {
		t.Fatalf("RevokeTrustDir failed: path=%q removed=%v err=%v", revokedPath, removed, err)
	}
	trusted, err = IsDirTrusted(realDir)
	if err != nil || trusted {
		t.Fatalf("expected untrusted after revoke, got trusted=%v err=%v", trusted, err)
	}
	dirs, err = ListTrustedDirs()
	if err != nil || len(dirs) != 0 {
		t.Fatalf("expected empty trust list after revoke, got %v err=%v", dirs, err)
	}
}
