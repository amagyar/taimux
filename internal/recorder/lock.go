package recorder

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// lockRootFile acquires a flock advisory lock on name inside root using O_NOFOLLOW.
// When shared is true and create is false, missing lock files return (noop, nil)
// so read-only legacy recordings are never modified.
func lockRootFile(root *os.Root, name string, shared bool, create bool) (func(), error) {
	flags := os.O_RDWR | syscall.O_NOFOLLOW
	if create {
		flags |= os.O_CREATE
	} else if shared {
		flags = os.O_RDONLY | syscall.O_NOFOLLOW
	}
	var (
		f   *os.File
		err error
	)
	attempts := 1
	if create {
		attempts = 5
	}
	for i := 0; i < attempts; i++ {
		f, err = root.OpenFile(name, flags, 0o600)
		if err == nil || !create || !os.IsNotExist(err) {
			break
		}
		time.Sleep(time.Duration(i+1) * 5 * time.Millisecond)
	}
	if err != nil {
		if !create && os.IsNotExist(err) {
			return func() {}, nil
		}
		return nil, fmt.Errorf("open lock file %s: %w", name, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat lock file %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("lock path %s must be a regular file", name)
	}

	how := syscall.LOCK_EX
	if shared {
		how = syscall.LOCK_SH
	}
	for {
		err = syscall.Flock(int(f.Fd()), how)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		break
	}
	if err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
			return nil, fmt.Errorf("file locking unsupported on recording filesystem (%s): %w", name, err)
		}
		return nil, fmt.Errorf("acquire file lock %s: %w", name, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
