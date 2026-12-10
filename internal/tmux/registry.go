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
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
	"golang.org/x/sys/unix"
)

const (
	policyVersion          = 1
	registryVersionNative  = 1
	registryVersionCurrent = 2
	transportNative        = "native"
	transportContainer     = "container"
	transportVersionV1     = 1

	CleanupScopeProcessTree  = "process_tree"
	CleanupScopeOSSession    = "inherited_os_session"
	CleanupScopePIDNamespace = "pid_namespace"
	CleanupScopeContainer    = "dedicated_container"
	CleanupScopeUnverified   = "legacy_unverified"
)

type containerRuntime struct {
	Engine         string `json:"engine"`
	EngineContext  string `json:"engine_context,omitempty"`
	ContainerID    string `json:"container_id"`
	ContainerName  string `json:"container_name,omitempty"`
	OwnershipLabel string `json:"ownership_label"`
	ImageID        string `json:"image_id"`
	SocketPath     string `json:"socket_path"`
	WorkDirHost    string `json:"workdir_host,omitempty"`
	WorkDirGuest   string `json:"workdir_guest,omitempty"`
}

type containerInspection struct {
	Exists        bool
	Running       bool
	ContainerID   string
	EngineContext string
	ImageID       string
	Labels        map[string]string
	PID           int
	ExitCode      int
}

type sessionRecord struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	ExecutionMode    string            `json:"execution_mode,omitempty"`
	Transport        string            `json:"transport,omitempty"`
	TransportVersion int               `json:"transport_version,omitempty"`
	CleanupScope     string            `json:"cleanup_scope,omitempty"`
	Endpoint         string            `json:"endpoint,omitempty"`
	PolicyVersion    int               `json:"policy_version"`
	Protected        bool              `json:"protected"`
	RequireWatcher   bool              `json:"require_watcher,omitempty"`
	Legacy           bool              `json:"legacy,omitempty"`
	Driver           string            `json:"driver,omitempty"`
	Server           processIdentity   `json:"server,omitempty"`
	TmuxID           string            `json:"tmux_id"`
	RunDir           string            `json:"run_dir,omitempty"`
	SocketDevice     uint64            `json:"socket_device,omitempty"`
	SocketInode      uint64            `json:"socket_inode,omitempty"`
	ProcessSessions  []processSession  `json:"process_sessions,omitempty"`
	PIDNamespace     uint64            `json:"pid_namespace,omitempty"`
	NamespaceLeader  processIdentity   `json:"namespace_leader,omitempty"`
	Runtime          *containerRuntime `json:"runtime,omitempty"`
	TeardownState    string            `json:"teardown_state,omitempty"`
	TeardownError    string            `json:"teardown_error,omitempty"`
}

func (r sessionRecord) effectiveTransport() string {
	if strings.TrimSpace(r.Transport) == "" {
		return transportNative
	}
	return strings.ToLower(strings.TrimSpace(r.Transport))
}

func (r sessionRecord) isContained() bool {
	return r.effectiveTransport() == transportContainer
}

func (r sessionRecord) effectiveExecutionMode() string {
	if m := strings.TrimSpace(r.ExecutionMode); m != "" {
		return m
	}
	if r.isContained() {
		return "full"
	}
	return "native"
}

func (r sessionRecord) effectiveCleanupScope() string {
	if s := strings.TrimSpace(r.CleanupScope); s != "" {
		return s
	}
	if r.isContained() {
		return CleanupScopeContainer
	}
	if r.Legacy {
		return CleanupScopeUnverified
	}
	if r.Protected {
		switch strings.ToLower(strings.TrimSpace(r.Driver)) {
		case "seatbelt":
			return CleanupScopeOSSession
		case "bwrap":
			return CleanupScopePIDNamespace
		}
	}
	return CleanupScopeProcessTree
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
	r := registry{Version: registryVersionCurrent, Namespace: c.Socket, Sessions: map[string]sessionRecord{}}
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
	if (r.Version != registryVersionNative && r.Version != registryVersionCurrent) || r.Namespace != c.Socket || r.Sessions == nil {
		return r, fmt.Errorf("unsupported or mismatched session registry (version=%d)", r.Version)
	}
	for name, rec := range r.Sessions {
		if err := validateSessionRecord(name, rec, dir); err != nil {
			return r, err
		}
	}
	return r, nil
}

// RegisteredSessionID returns the immutable session ID recorded in the namespace
// registry for name, or "" if no matching record exists.
func (c *Client) RegisteredSessionID(name string) string {
	r, err := c.readRegistry()
	if err != nil {
		return ""
	}
	if rec, ok := r.Sessions[name]; ok {
		return rec.ID
	}
	return ""
}

// DiscoverNamespaces scans the owner-verified local taimux state root and returns
// the sorted list of logical namespace names with valid registries.
func DiscoverNamespaces() ([]string, error) {
	return DiscoverNamespacesIn(filepath.Join("/tmp", fmt.Sprintf("taimux-state-%d", os.Getuid())))
}

// DiscoverNamespacesIn scans dir for owner-verified namespace registries and returns
// the sorted list of discovered logical namespace names. If dir does not exist, it
// returns nil without creating any directories.
func DiscoverNamespacesIn(dir string) ([]string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm()&0077 != 0 || !ok || int(st.Uid) != os.Getuid() {
		return nil, fmt.Errorf("unsafe taimux state directory %q: must be an owner-only directory", dir)
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(resolvedDir)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	var namespaces []string
	for _, entry := range entries {
		name := entry.Name()
		if name == "snapshots" || name == "" {
			continue
		}
		sub := filepath.Join(resolvedDir, name)
		sfi, err := os.Lstat(sub)
		if err != nil || !sfi.IsDir() || sfi.Mode()&os.ModeSymlink != 0 || sfi.Mode().Perm()&0077 != 0 {
			continue
		}
		sst, ok := sfi.Sys().(*syscall.Stat_t)
		if !ok || int(sst.Uid) != os.Getuid() {
			continue
		}
		root, err := os.OpenRoot(sub)
		if err != nil {
			continue
		}
		data, err := root.ReadFile("registry.json")
		_ = root.Close()
		if err != nil {
			continue
		}
		var r registry
		if err := json.Unmarshal(data, &r); err != nil {
			continue
		}
		if (r.Version != registryVersionNative && r.Version != registryVersionCurrent) || strings.TrimSpace(r.Namespace) == "" || len(r.Sessions) == 0 {
			continue
		}
		sum := sha256.Sum256([]byte(r.Namespace))
		if hex.EncodeToString(sum[:12]) != name {
			continue
		}
		if _, dup := seen[r.Namespace]; !dup {
			seen[r.Namespace] = struct{}{}
			namespaces = append(namespaces, r.Namespace)
		}
	}
	sort.Strings(namespaces)
	return namespaces, nil
}

func validateSessionRecord(name string, rec sessionRecord, dir string) error {
	if rec.Name != name || rec.ID == "" || rec.TmuxID == "" {
		return fmt.Errorf("invalid session record for %q", name)
	}
	switch rec.effectiveTransport() {
	case transportNative:
		if rec.TransportVersion != 0 && rec.TransportVersion != transportVersionV1 {
			return fmt.Errorf("unsupported native transport version %d for session %q", rec.TransportVersion, name)
		}
		if rec.Server.PID <= 0 {
			return fmt.Errorf("invalid session record for %q: missing host server PID", name)
		}
		if rec.Protected && (rec.PolicyVersion != policyVersion || rec.Endpoint == "" || !filepath.IsAbs(rec.Endpoint) || rec.SocketInode == 0 || rec.Endpoint != filepath.Join(dir, rec.ID+".sock")) {
			return fmt.Errorf("invalid protected endpoint for %q", name)
		}
	case transportContainer:
		if rec.TransportVersion != transportVersionV1 {
			return fmt.Errorf("unsupported container transport version %d for session %q", rec.TransportVersion, name)
		}
		if !rec.Protected || rec.PolicyVersion != policyVersion {
			return fmt.Errorf("invalid contained session policy metadata for %q", name)
		}
		if rec.Server.PID != 0 || rec.SocketInode != 0 {
			return fmt.Errorf("invalid contained session record for %q: host PID/socket fields must not be synthesized", name)
		}
		if rec.Runtime == nil || strings.TrimSpace(rec.Runtime.Engine) == "" || strings.TrimSpace(rec.Runtime.ContainerID) == "" || strings.TrimSpace(rec.Runtime.OwnershipLabel) == "" || strings.TrimSpace(rec.Runtime.ImageID) == "" || strings.TrimSpace(rec.Runtime.SocketPath) == "" {
			return fmt.Errorf("incomplete container runtime ownership for %q", name)
		}
	default:
		return fmt.Errorf("unsupported transport %q (version %d) for session %q", rec.Transport, rec.TransportVersion, name)
	}
	return nil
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
	if r.Version < registryVersionCurrent {
		r.Version = registryVersionCurrent
	}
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
		b.record = &rec
		if rec.isContained() {
			if err := b.verifyContainerOwnership(ctx, rec); err != nil {
				return nil, err
			}
		} else {
			if !rec.Server.matches() {
				return nil, fmt.Errorf("session %q has a stale server identity; restart the session", name)
			}
			b.endpoint = rec.Endpoint
		}
		sep := metadataSeparator()
		out, stderr, err := b.runDirect(ctx, false, "display-message", "-p", "-t", rec.TmuxID+":", "#{session_name}"+sep+"#{@taimux_id}")
		if err != nil || strings.TrimSpace(out) != rec.Name+sep+rec.ID {
			return nil, fmt.Errorf("session %q identity mismatch or unavailable endpoint (%s)", name, strings.TrimSpace(stderr))
		}
	}
	return &b, nil
}

func (c *Client) verifyContainerOwnership(ctx context.Context, rec sessionRecord) error {
	if rec.Runtime == nil {
		return fmt.Errorf("session %q has missing container runtime ownership", rec.Name)
	}
	inspectFn := c.containerInspector
	if inspectFn == nil {
		inspectFn = defaultInspectContainer
	}
	info, err := inspectFn(ctx, rec.Runtime)
	if err != nil {
		return fmt.Errorf("session %q container ownership inspection failed: %w", rec.Name, err)
	}
	if !info.Exists {
		return fmt.Errorf("session %q container %s no longer exists", rec.Name, rec.Runtime.ContainerID)
	}
	if info.ContainerID != "" && info.ContainerID != rec.Runtime.ContainerID {
		return fmt.Errorf("session %q container identity mismatch: expected %s, got %s", rec.Name, rec.Runtime.ContainerID, info.ContainerID)
	}
	if rec.Runtime.EngineContext != "" && info.EngineContext != "" && info.EngineContext != rec.Runtime.EngineContext {
		return fmt.Errorf("session %q engine context changed: expected %q, got %q", rec.Name, rec.Runtime.EngineContext, info.EngineContext)
	}
	if rec.Runtime.ImageID != "" && info.ImageID != "" && info.ImageID != rec.Runtime.ImageID {
		return fmt.Errorf("session %q image identity mismatch: expected %s, got %s", rec.Name, rec.Runtime.ImageID, info.ImageID)
	}
	if info.Labels["taimux.session_id"] != rec.ID || info.Labels["taimux.namespace"] != c.Socket || info.Labels["taimux.ownership"] != rec.Runtime.OwnershipLabel {
		return fmt.Errorf("session %q container ownership labels do not match recorded session", rec.Name)
	}
	if !info.Running {
		return fmt.Errorf("session %q container %s is not running", rec.Name, rec.Runtime.ContainerID)
	}
	return nil
}

func defaultInspectContainer(ctx context.Context, rt *containerRuntime) (containerInspection, error) {
	adapter := sandbox.NewEngineAdapter(rt.Engine, "", nil)
	status, err := adapter.Probe(ctx)
	if err != nil {
		return containerInspection{}, err
	}
	info, err := sandbox.InspectContainer(ctx, adapter, rt.ContainerID)
	if err != nil {
		return containerInspection{}, err
	}
	return containerInspection{
		Exists:        info.Exists,
		Running:       info.Running,
		ContainerID:   info.ID,
		EngineContext: status.Context,
		ImageID:       info.ImageID,
		Labels:        info.Labels,
		PID:           info.PID,
		ExitCode:      info.ExitCode,
	}, nil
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
