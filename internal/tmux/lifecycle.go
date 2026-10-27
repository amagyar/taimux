package tmux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/adev/taimux/internal/sandbox"
	"golang.org/x/sys/unix"
)

func (c *Client) Start(ctx context.Context, opts StartOptions) (*SessionInfo, error) {
	var err error
	name := strings.TrimSpace(opts.Name)
	if name == "" || strings.ContainsAny(name, ":.\n\r\t") {
		return nil, fmt.Errorf("invalid session name %q", name)
	}
	opts.Name = name
	if opts.WorkDir == "" {
		opts.WorkDir, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	}
	opts.WorkDir, err = filepath.Abs(opts.WorkDir)
	if err != nil {
		return nil, err
	}
	opts.SandboxPolicy.WorkDir = opts.WorkDir
	unlock, err := c.lockRegistry(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	r, err := c.readRegistry()
	if err != nil {
		return nil, err
	}
	if rec, ok := r.Sessions[name]; ok {
		if rec.Server.matches() {
			probe := *c
			probe.bound = true
			probe.endpoint = rec.Endpoint
			probe.record = &rec
			_, stderr, probeErr := probe.runDirect(ctx, false, "has-session", "-t", rec.TmuxID)
			if probeErr == nil {
				return nil, fmt.Errorf("session %q already exists", name)
			}
			if !strings.Contains(strings.ToLower(stderr), "can't find session") {
				return nil, fmt.Errorf("session %q has an unavailable endpoint; refusing to reuse it", name)
			}
		}
		delete(r.Sessions, name)
	}
	raw := *c
	raw.bound = true
	raw.endpoint = ""
	raw.record = nil
	if raw.HasSession(ctx, name) {
		return nil, fmt.Errorf("session %q already exists on the legacy namespace socket", name)
	}
	rec := sessionRecord{ID: randomSessionID(), Name: name, Protected: opts.SandboxPolicy.Enabled, PolicyVersion: policyVersion}
	b := raw
	b.record = &rec
	if rec.Protected {
		runtimeRoot, err := privateDirectory(filepath.Join("/tmp", fmt.Sprintf("taimux-run-%d", os.Getuid())))
		if err != nil {
			return nil, err
		}
		rec.RunDir = filepath.Join(runtimeRoot, rec.ID)
		if err := os.Mkdir(rec.RunDir, 0700); err != nil {
			return nil, err
		}
		rec.RunDir, _ = filepath.EvalSymlinks(rec.RunDir)
		rec.Endpoint = filepath.Join(rec.RunDir, "tmux.sock")
		b.endpoint = rec.Endpoint
		if err := b.launchServer(ctx, opts.SandboxPolicy, &rec, opts.Command); err != nil {
			_ = os.RemoveAll(rec.RunDir)
			return nil, err
		}
		// A socket hard link in host-only state pins the actual socket inode.
		// Checking a mutable pathname before exec would leave a TOCTOU window.
		namespaceDir, err := c.registryDir()
		if err != nil {
			return nil, err
		}
		alias := filepath.Join(namespaceDir, rec.ID+".sock")
		if err := os.Link(rec.Endpoint, alias); err != nil {
			_, _, _ = b.runDirect(context.Background(), false, "kill-server")
			return nil, fmt.Errorf("cannot pin protected control socket: %w", err)
		}
		rec.Endpoint = alias
		b.endpoint = alias

	}
	success := false
	defer func() {
		if !success {
			if rec.Protected {
				_, _, _ = b.runDirect(context.Background(), false, "kill-server")
			} else {
				_, _, _ = b.runDirect(context.Background(), false, "kill-session", "-t", "="+name)
			}
		}
	}()
	info, err := b.startPane(ctx, opts)
	if err != nil {
		return nil, err
	}
	sep := metadataSeparator()
	meta, stderr, err := b.runDirect(ctx, false, "display-message", "-p", "-t", "="+name+":", "#{session_id}"+sep+"#{pid}")
	if err != nil {
		return nil, fmt.Errorf("read new session identity: %w (%s)", err, stderr)
	}
	fields := strings.Split(strings.TrimSpace(meta), sep)
	if len(fields) != 2 {
		return nil, fmt.Errorf("missing new session identity")
	}
	rec.TmuxID = fields[0]
	pid, err := strconv.Atoi(fields[1])
	if err != nil {
		return nil, err
	}
	if !rec.Protected {
		rec.Server, err = identifyProcess(pid)
		if err != nil {
			return nil, err
		}
	}
	if _, stderr, err := b.runDirect(ctx, false, "set-option", "-t", rec.TmuxID, "@taimux_id", rec.ID); err != nil {
		return nil, fmt.Errorf("set session identity: %w (%s)", err, stderr)
	}
	if rec.Protected {
		if err := captureProcessOwnership(ctx, &b, &rec); err != nil {
			return nil, err
		}
		if _, stderr, err := b.runDirect(ctx, false, "set-option", "-s", "exit-empty", "on"); err != nil {
			return nil, fmt.Errorf("set server lifetime: %w (%s)", err, stderr)
		}
	}
	r.Sessions[name] = rec
	if err := c.writeRegistry(r); err != nil {
		return nil, err
	}
	success = true
	info.ID = rec.ID
	info.PolicyVersion = rec.PolicyVersion
	info.Protection = "unrestricted"
	if rec.Protected {
		info.Protection = "protected"
	}
	return info, nil
}

func (c *Client) launchServer(ctx context.Context, p sandbox.Policy, rec *sessionRecord, command []string) error {
	protectedRoot, err := stateRoot()
	if err != nil {
		return err
	}
	initial := os.Getenv("SHELL")
	if initial == "" {
		initial = "/bin/sh"
	}
	if len(command) > 0 {
		initial = command[0]
	}
	spec, err := sandbox.ServerLaunch(ctx, c.Binary, rec.Endpoint, rec.RunDir, protectedRoot, p, initial)
	if err != nil {
		return err
	}
	defer spec.Close()
	rec.Driver = spec.Driver
	log, err := os.OpenFile(filepath.Join(rec.RunDir, "server.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(spec.Args[0], spec.Args[1:]...)
	cmd.ExtraFiles = spec.Files
	cmd.Env = cleanTmuxEnv(os.Environ())
	cmd.Stdout = log
	cmd.Stderr = log
	// A foreground tmux server (-D) does not daemonize itself. Give it a new
	// session so it cannot retain the CLI's controlling terminal: after the CLI
	// exits its orphaned background group would get EIO reading that terminal
	// when a human attaches from it.
	cmd.SysProcAttr = &unix.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start confined tmux server: %w", err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		if _, err := os.Stat(rec.Endpoint); err == nil {
			fi, statErr := os.Lstat(rec.Endpoint)
			if statErr != nil {
				return statErr
			}
			stat, ok := fi.Sys().(*syscall.Stat_t)
			if !ok || fi.Mode()&os.ModeSocket == 0 {
				return fmt.Errorf("server endpoint is not a Unix socket")
			}
			rec.SocketDevice = uint64(stat.Dev)
			rec.SocketInode = stat.Ino
			rec.Server, err = identifyProcess(cmd.Process.Pid)
			return err
		}
		select {
		case err := <-ended:
			data, _ := os.ReadFile(filepath.Join(rec.RunDir, "server.log"))
			return fmt.Errorf("confined server failed: %v (%s)", err, strings.TrimSpace(string(data)))
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return ctx.Err()
		case <-deadline.C:
			_ = cmd.Process.Kill()
			return fmt.Errorf("timed out starting confined tmux server")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (c *Client) List(ctx context.Context) ([]SessionInfo, error) {
	if c.bound {
		return c.listRaw(ctx)
	}
	r, err := c.readRegistry()
	if err != nil {
		return nil, err
	}
	raw := *c
	raw.bound = true
	result, err := raw.listRaw(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := range result {
		result[i].Protection = "legacy_unverified"
		if rec, ok := r.Sessions[result[i].Name]; ok {
			if rec.Endpoint != "" {
				return nil, fmt.Errorf("session name %q collides with a registered endpoint", rec.Name)
			}
			if _, err := c.sessionClient(ctx, rec.Name); err != nil {
				return nil, err
			}
			result[i].ID = rec.ID
			result[i].PolicyVersion = rec.PolicyVersion
			result[i].Protection = "unrestricted"
			seen[rec.Name] = true
		}
	}
	for name, rec := range r.Sessions {
		if seen[name] || !rec.Server.matches() {
			continue
		}
		b, err := c.sessionClient(ctx, name)
		if err != nil {
			return nil, err
		}
		list, err := b.listRaw(ctx)
		if err != nil {
			return nil, err
		}
		for _, info := range list {
			if info.Name == name {
				info.ID = rec.ID
				info.PolicyVersion = rec.PolicyVersion
				info.Protection = "protected"
				result = append(result, info)
			}
		}
	}
	return result, nil
}

func (c *Client) Kill(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("session name cannot be empty")
	}
	if c.bound && c.record != nil && c.record.Protected {
		return c.terminateProtected(ctx, *c.record)
	}
	if !c.bound {
		r, err := c.readRegistry()
		if err != nil {
			return err
		}
		if rec, ok := r.Sessions[name]; ok && rec.Protected {
			return c.terminateProtected(ctx, rec)
		}
	}
	b, err := c.sessionClient(ctx, name)
	if err != nil {
		return err
	}
	if !b.HasSession(ctx, name) {
		return fmt.Errorf("no session named %q", name)
	}
	out, stderr, err := b.runDirect(ctx, false, "list-panes", "-s", "-t", "="+name, "-F", "#{pane_pid}")
	if err != nil {
		return fmt.Errorf("inspect session processes: %w (%s)", err, stderr)
	}
	var roots []int
	for _, f := range strings.Fields(out) {
		pid, err := strconv.Atoi(f)
		if err != nil {
			return err
		}
		roots = append(roots, pid)
	}
	if b.record != nil && b.record.Protected {
		roots = []int{b.record.Server.PID}
	}
	ids, err := freezeDescendants(ctx, roots)
	if err != nil {
		return err
	}
	defer resumeProcesses(ids)
	// Protected trees include the stopped server. Terminate those directly;
	// shared unrestricted servers remain responsive for ordinary session removal.
	if b.record == nil || !b.record.Protected {
		if err := b.removeWatchSession(ctx, name); err != nil {
			return err
		}
		if _, stderr, err := b.runDirect(ctx, false, "kill-session", "-t", "="+name); err != nil {
			return fmt.Errorf("kill session: %w (%s)", err, stderr)
		}
	}
	if err := terminateProcesses(ctx, ids); err != nil {
		return fmt.Errorf("session %q termination incomplete: %w", name, err)
	}
	if b.HasSession(ctx, name) {
		return fmt.Errorf("session %q remains active", name)
	}
	base := *c
	base.bound = false
	unlock, err := base.lockRegistry(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	r, err := base.readRegistry()
	if err != nil {
		return err
	}
	if b.record != nil {
		if current, ok := r.Sessions[name]; ok && current.ID == b.record.ID {
			delete(r.Sessions, name)
			if b.record.Protected {
				dir, err := base.registryDir()
				if err != nil {
					return err
				}
				root, err := os.OpenRoot(dir)
				if err != nil {
					return err
				}
				err = root.Remove(b.record.ID + ".sock")
				root.Close()
				if err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			return base.writeRegistry(r)
		}
	}
	return nil
}

// EmergencyKill requires the identity captured when the watcher attached. A
// later session with the same display name can never become the kill target.
func (c *Client) EmergencyKill(ctx context.Context, name, id string, expectedServer ...string) error {
	r, err := c.readRegistry()
	if err != nil {
		return err
	}
	rec, ok := r.Sessions[name]
	if !ok {
		if !strings.HasPrefix(id, "legacy:") {
			if len(expectedServer) == 1 {
				fields := strings.SplitN(expectedServer[0], ":", 2)
				if len(fields) != 2 {
					return fmt.Errorf("invalid expected server identity")
				}
				pid, err := strconv.Atoi(fields[0])
				if err != nil || pid <= 1 {
					return fmt.Errorf("invalid expected server PID")
				}
				if !(processIdentity{PID: pid, Start: fields[1]}).matches() {
					return nil
				}
			}
			return fmt.Errorf("emergency target %q is missing from the registry; termination cannot be verified", name)
		}
		fields := strings.Split(id, ":")
		if len(fields) != 4 {
			return fmt.Errorf("invalid legacy watch identity")
		}
		pid, err := strconv.Atoi(fields[1])
		if err != nil {
			return err
		}
		server := processIdentity{PID: pid, Start: fields[2]}
		if !server.matches() {
			return nil
		}
		legacy := *c
		legacy.bound = true
		legacy.record = &sessionRecord{Name: name, TmuxID: fields[3], Server: server}
		if !legacy.HasSession(ctx, name) {
			return nil
		}
		return legacy.Kill(ctx, name)
	}
	if rec.ID != id {
		return fmt.Errorf("emergency target identity mismatch for %q", name)
	}
	if rec.Protected {
		return c.terminateProtected(ctx, rec)
	}
	if !rec.Server.matches() {
		return nil
	}
	return c.Kill(ctx, name)
}

func (c *Client) KillAll(ctx context.Context) error {
	r, err := c.readRegistry()
	if err != nil {
		return err
	}
	// Stop isolated protected servers without a preliminary IPC list/capture.
	for _, rec := range r.Sessions {
		if rec.Protected {
			if err := c.terminateProtected(ctx, rec); err != nil {
				return err
			}
		}
	}
	sessions, err := c.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if err := c.Kill(ctx, s.Name); err != nil {
			return err
		}
	}
	// An empty legacy server might have no sessions but still have control clients.
	raw := *c
	raw.bound = true
	raw.endpoint = ""
	_, stderr, err := raw.runDirect(ctx, false, "kill-server")
	if err != nil && !isNoServerError(stderr) {
		return fmt.Errorf("kill namespace server: %w (%s)", err, stderr)
	}
	return nil
}

func (c *Client) terminateProtected(ctx context.Context, rec sessionRecord) error {
	ids, err := freezeProtected(ctx, rec)
	if err != nil {
		return err
	}
	defer resumeProcesses(ids)
	if err := terminateProcesses(ctx, ids); err != nil {
		return fmt.Errorf("protected session %q termination incomplete: %w", rec.Name, err)
	}
	base := *c
	base.bound = false
	unlock, err := base.lockRegistry(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	r, err := base.readRegistry()
	if err != nil {
		return err
	}
	if current, ok := r.Sessions[rec.Name]; ok && current.ID == rec.ID {
		dir, err := base.registryDir()
		if err != nil {
			return err
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		err = root.Remove(rec.ID + ".sock")
		root.Close()
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		delete(r.Sessions, rec.Name)
		return base.writeRegistry(r)
	}
	return nil
}
