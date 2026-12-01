package tmux

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const policyVersion = 1

type sessionRecord struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Endpoint        string           `json:"endpoint,omitempty"`
	PolicyVersion   int              `json:"policy_version"`
	Protected       bool             `json:"protected"`
	Legacy          bool             `json:"legacy,omitempty"`
	Driver          string           `json:"driver,omitempty"`
	Server          processIdentity  `json:"server"`
	TmuxID          string           `json:"tmux_id"`
	RunDir          string           `json:"run_dir,omitempty"`
	SocketDevice    uint64           `json:"socket_device,omitempty"`
	SocketInode     uint64           `json:"socket_inode,omitempty"`
	ProcessSessions []processSession `json:"process_sessions,omitempty"`
	PIDNamespace    uint64           `json:"pid_namespace,omitempty"`
	NamespaceLeader processIdentity  `json:"namespace_leader,omitempty"`
}
type registry struct {
	Version   int                      `json:"version"`
	Namespace string                   `json:"namespace"`
	Sessions  map[string]sessionRecord `json:"sessions"`
}

func stateRoot() (string, error) {
	return privateDirectory(filepath.Join("/tmp", fmt.Sprintf("taimux-state-%d", os.Getuid())))
}
func privateDirectory(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm()&0077 != 0 || !ok || int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("unsafe taimux state directory %q: must be an owner-only directory", dir)
	}
	return filepath.EvalSymlinks(dir)
}
func (c *Client) registryDir() (string, error) {
	root, err := stateRoot()
	if c.stateDirectory != "" {
		root, err = privateDirectory(c.stateDirectory)
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(c.Socket))
	dir := filepath.Join(root, hex.EncodeToString(sum[:12]))
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("unsafe namespace registry %q", dir)
	}
	return dir, nil
}
func (c *Client) readRegistry() (registry, error) {
	r := registry{Version: 1, Namespace: c.Socket, Sessions: map[string]sessionRecord{}}
	dir, err := c.registryDir()
	if err != nil {
		return r, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return r, err
	}
	defer root.Close()
	data, err := root.ReadFile("registry.json")
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, fmt.Errorf("invalid session registry: %w", err)
	}
	if r.Version != 1 || r.Namespace != c.Socket || r.Sessions == nil {
		return r, fmt.Errorf("unsupported or mismatched session registry")
	}
	for name, rec := range r.Sessions {
		if rec.Name != name || rec.ID == "" || rec.TmuxID == "" || rec.Server.PID <= 0 {
			return r, fmt.Errorf("invalid session record for %q", name)
		}
		if rec.Protected && (rec.PolicyVersion != policyVersion || rec.Endpoint == "" || !filepath.IsAbs(rec.Endpoint) || rec.SocketInode == 0 || rec.Endpoint != filepath.Join(dir, rec.ID+".sock")) {
			return r, fmt.Errorf("invalid protected endpoint for %q", name)
		}
	}
	return r, nil
}
func (c *Client) lockRegistry(ctx context.Context) (func(), error) {
	dir, err := c.registryDir()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	f, err := root.OpenFile("registry.lock", os.O_CREATE|os.O_RDWR, 0600)
	root.Close()
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); f.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}
func (c *Client) writeRegistry(r registry) error {
	dir, err := c.registryDir()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := "registry-" + randomSessionID() + ".tmp"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(tmp, "registry.json")
}
func randomSessionID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// sessionClient binds all subsequent commands (including untargeted wait-for
// and control-client attachment) to one endpoint. Registry errors never fall
// through to the legacy unrestricted socket.
func (c *Client) sessionClient(ctx context.Context, name string) (*Client, error) {
	if c.bound {
		return c, nil
	}
	r, err := c.readRegistry()
	if err != nil {
		return nil, err
	}
	b := *c
	b.bound = true
	if rec, ok := r.Sessions[strings.TrimSpace(name)]; ok {
		if !rec.Server.matches() {
			return nil, fmt.Errorf("session %q has a stale server identity; restart the session", name)
		}
		b.endpoint = rec.Endpoint
		b.record = &rec
		sep := metadataSeparator()
		out, stderr, err := b.runDirect(ctx, false, "display-message", "-p", "-t", rec.TmuxID+":", "#{session_name}"+sep+"#{@taimux_id}")
		if err != nil || strings.TrimSpace(out) != rec.Name+sep+rec.ID {
			return nil, fmt.Errorf("session %q identity mismatch or unavailable endpoint (%s)", name, strings.TrimSpace(stderr))
		}
	}
	return &b, nil
}

func (c *Client) routeTarget(ctx context.Context, args []string) (*Client, error) {
	if c.bound {
		return c, nil
	}
	for i, arg := range args {
		if arg == "-t" && i+1 < len(args) {
			name := strings.TrimPrefix(args[i+1], "=")
			name = strings.SplitN(name, ":", 2)[0]
			if name != "" {
				return c.sessionClient(ctx, name)
			}
		}
	}
	return c, nil
}

// Older tmux releases sanitize literal control characters (including tabs) in
// command output. A printable per-query nonce avoids both that conversion and
// ambiguity with user-controlled session names or executable filenames.
func metadataSeparator() string { return "__taimux_" + randomSessionID() + "__" }
