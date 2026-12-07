package tmux

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZshBootstrapShimOwnerOnlyAndPermissions(t *testing.T) {
	base := t.TempDir()
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "zdotdir")

	got, err := ensureZshNoHistoryShimAt(target)
	if err != nil {
		t.Fatalf("ensureZshNoHistoryShimAt failed: %v", err)
	}
	fi, err := os.Lstat(got)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 dir, got mode=%o", fi.Mode().Perm())
	}

	for _, name := range []string{".zshenv", ".zprofile", ".zshrc", ".zlogin"} {
		p := filepath.Join(got, name)
		stat, err := os.Lstat(p)
		if err != nil {
			t.Fatalf("missing shim file %s: %v", name, err)
		}
		if !stat.Mode().IsRegular() || stat.Mode().Perm() != 0o600 {
			t.Fatalf("expected regular 0600 file for %s, got mode=%o", name, stat.Mode().Perm())
		}
	}

	// Default helper uses per-UID stateRoot(), never shared /tmp/taimux-zdotdir.
	defaultDir, err := ensureZshNoHistoryShim()
	if err != nil {
		t.Fatalf("ensureZshNoHistoryShim failed: %v", err)
	}
	if strings.HasSuffix(defaultDir, "/taimux-zdotdir") {
		t.Fatalf("default zdotdir must not use shared /tmp/taimux-zdotdir, got %q", defaultDir)
	}
}

func TestZshBootstrapShimFailsClosedOnUnsafeTargets(t *testing.T) {
	// 1. Target directory is a symlink.
	parent1 := t.TempDir()
	realDir := filepath.Join(parent1, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(parent1, "zdotdir-link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureZshNoHistoryShimAt(linkDir); err == nil {
		t.Fatalf("expected symlinked bootstrap directory to fail closed")
	}

	// 2. Target directory has 0755 or 0777 permissions.
	for _, perm := range []os.FileMode{0o755, 0o777} {
		dir := filepath.Join(t.TempDir(), "unsafe-mode")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, perm); err != nil {
			t.Fatal(err)
		}
		if _, err := ensureZshNoHistoryShimAt(dir); err == nil {
			t.Fatalf("expected bootstrap directory with mode %o to fail closed", perm)
		}
	}

	// 3. Target directory contains a pre-planted symlinked .zshenv.
	parent3 := t.TempDir()
	victim := filepath.Join(parent3, "victim.txt")
	if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir3 := filepath.Join(parent3, "zdotdir")
	if err := os.Mkdir(dir3, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir3, ".zshenv")); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureZshNoHistoryShimAt(dir3); err == nil {
		t.Fatalf("expected pre-planted symlinked .zshenv to fail closed")
	}
	data, err := os.ReadFile(victim)
	if err != nil || string(data) != "untouched" {
		t.Fatalf("symlink target was modified! got %q err=%v", string(data), err)
	}

	// 4. startPane fails closed when unrestricted zsh stateDirectory/zdotdir is group/world-writable.
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	badZdot := filepath.Join(stateDir, "zdotdir")
	if err := os.Mkdir(badZdot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(badZdot, 0o777); err != nil {
		t.Fatal(err)
	}
	client := &Client{
		Binary:         "/usr/bin/false",
		Socket:         "taimux-unsafe-zdot",
		bound:          true,
		stateDirectory: stateDir,
	}
	if _, err := client.startPane(context.Background(), StartOptions{
		Name:    "ztest",
		Command: []string{"/bin/zsh"},
	}); err == nil || !strings.Contains(err.Error(), "zsh bootstrap") {
		t.Fatalf("expected startPane to fail closed on unsafe zdotdir, got %v", err)
	}
}
