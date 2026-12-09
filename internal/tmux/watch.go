package tmux

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// AttachOptions configures attaching a human terminal client to a session.
type AttachOptions struct {
	Name   string
	Watch  bool
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// BuildAttachArgs returns the tmux arguments used to attach to a session interactively or in watch mode.
func (c *Client) BuildAttachArgs(name string, watch bool) []string {
	if !c.bound {
		b, err := c.sessionClient(context.Background(), name)
		if err != nil {
			return []string{"--invalid-session-endpoint"}
		}
		if watch {
			b.watchTarget = b.watchSessionTarget(context.Background(), name)
		}
		return b.BuildAttachArgs(name, watch)
	}
	target := c.sessionTarget(strings.TrimSpace(name))
	if watch && c.watchTarget != "" {
		target = c.watchTarget
	}
	args := append(c.baseArgs(false), "attach-session", "-t", target)
	if watch {
		args = append(args, "-r", "-f", "read-only,ignore-size")
	} else {
		args = append(args, "-f", "ignore-size")
	}
	return args
}

func (c *Client) watchProtection() string {
	if c.record == nil {
		return "legacy_unverified"
	}
	if c.record.Protected {
		return "protected"
	}
	return "unrestricted"
}

func formatWatchHUD(protection string, useWatchName bool) (string, string) {
	badge := "UNRESTRICTED"
	badgeStyle := "#[bg=colour166]#[fg=colour255]#[bold]"
	switch protection {
	case "protected":
		badge = "SANDBOXED"
		badgeStyle = "#[bg=colour28]#[fg=colour255]#[bold]"
	case "legacy_unverified":
		badge = "LEGACY"
		badgeStyle = "#[bg=colour196]#[fg=colour255]#[bold]"
	}
	sessionToken := "#{session_name}"
	if useWatchName {
		sessionToken = "#{?@taimux_watch_source,#{@taimux_watch_name},#{session_name}}"
	}
	left := fmt.Sprintf(
		"#{?client_readonly,#[bg=colour196]#[fg=colour255]#[bold] TAIMUX WATCH #[default] %s %s #[default] #[fg=colour51]%s#[default] ,#[bg=colour28]#[fg=colour255]#[bold] TAIMUX INTERACTIVE #[default] %s %s #[default] #[fg=colour51]%s#[default] }",
		badgeStyle, badge, sessionToken,
		badgeStyle, badge, sessionToken,
	)
	right := "#{?client_readonly, #[fg=colour226][C-b d] Detach#[default] | #[fg=colour196]#[bold][C-k] EMERGENCY KILL , #[fg=colour226][C-b d] Detach#[default] }"
	return left, right
}

// ConfigureWatchMode configures the status bar HUD and emergency Ctrl+K kill switch on the session.
func (c *Client) ConfigureWatchMode(ctx context.Context, name string) error {
	if !c.bound {
		b, err := c.sessionClient(ctx, name)
		if err != nil {
			return err
		}
		return b.ConfigureWatchMode(ctx, name)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("session name cannot be empty")
	}
	unlock, err := c.lockRegistry(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	if err := c.cleanupLegacyWatchBinding(ctx); err != nil {
		return err
	}

	hudLeft, hudRight := formatWatchHUD(c.watchProtection(), true)
	sessionID, stderr, err := c.run(ctx, false, "display-message", "-p", "-t", "="+name+":", "#{session_id}")
	if err != nil {
		return fmt.Errorf("resolve watch target: %w (%s)", err, strings.TrimSpace(stderr))
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("empty watch session identity")
	}
	table := c.watchTable(sessionID)
	watchID, err := c.ensureWatchSession(ctx, name, sessionID)
	if err != nil {
		return err
	}
	c.watchTarget = watchID
	// detach-client -E runs a shell command without expanding tmux formats. Resolve
	// the immutable tmux session ID now and quote every argument for that shell.
	helper := c.helperBinary
	if helper == "" {
		var err error
		helper, err = os.Executable()
		if err != nil {
			return err
		}
	}
	identity := ""
	serverIdentity := ""
	if c.record != nil {
		identity = c.record.ID
		serverIdentity = fmt.Sprintf("%d:%s", c.record.Server.PID, c.record.Server.Start)
	} else {
		out, stderr, err := c.runDirect(ctx, false, "display-message", "-p", "-t", "="+name+":", "#{pid}")
		if err != nil {
			return fmt.Errorf("resolve legacy server identity: %w (%s)", err, stderr)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(out))
		if err != nil {
			return err
		}
		server, err := identifyProcess(pid)
		if err != nil {
			return err
		}
		identity = fmt.Sprintf("legacy:%d:%s:%s", server.PID, server.Start, sessionID)
		serverIdentity = fmt.Sprintf("%d:%s", server.PID, server.Start)
	}
	killArgs := []string{helper, "--socket", c.Socket, "--tmux-bin", c.Binary, "__watch-kill", "--session", name, "--identity", identity, "--server", serverIdentity}
	reattachArgs := []string{helper, "--socket", c.Socket, "--tmux-bin", c.Binary, "attach", "-w", name}

	killCmd := "if " + shellJoin(killArgs) + "; then printf '%s\\n' " + shellQuote("Session "+name+" was terminated.") + "; else printf '%s\\n' " + shellQuote("Emergency termination failed for session "+name+"; re-attaching watcher...") + " >&2; exec " + shellJoin(reattachArgs) + "; fi"

	cmds := [][]string{
		{"set-option", "-s", "set-clipboard", "off"},
		{"set-option", "-t", name, "status", "on"},
		{"set-option", "-t", name, "status-style", "bg=colour235,fg=colour255"},
		{"set-option", "-t", name, "status-left-length", "100"},
		{"set-option", "-t", name, "status-right-length", "80"},
		{"set-option", "-t", name, "status-left", hudLeft},
		{"set-option", "-t", name, "status-right", hudRight},
		// A watch-only table absorbs input and rearms itself after every key.
		// Ordinary clients keep the root table, including their normal Ctrl+K.
		{"bind-key", "-T", table, "C-k", "detach-client", "-E", killCmd},
		{"bind-key", "-T", table, "Any", "switch-client", "-T", table},
		{"bind-key", "-T", table, "C-b", "switch-client", "-T", table + "-prefix"},
		{"bind-key", "-T", table + "-prefix", "d", "detach-client"},
		{"bind-key", "-T", table + "-prefix", "Any", "switch-client", "-T", table},
		{"bind-key", "-T", table + "-prefix", "C-k", "detach-client", "-E", killCmd},
		{"set-option", "-t", watchID, "prefix", "None"},
		{"set-option", "-t", watchID, "prefix2", "None"},
		{"set-option", "-t", watchID, "key-table", table},
		{"set-option", "-t", watchID, "status", "on"},
		{"set-option", "-t", watchID, "status-style", "bg=colour235,fg=colour255"},
		{"set-option", "-t", watchID, "status-left-length", "100"},
		{"set-option", "-t", watchID, "status-right-length", "80"},
		{"set-option", "-t", watchID, "status-left", hudLeft},
		{"set-option", "-t", watchID, "status-right", hudRight},
	}

	for _, args := range cmds {
		if _, stderr, err := c.run(ctx, false, args...); err != nil {
			return fmt.Errorf("configure watch mode (%s): %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr))
		}
	}
	optionalCmds := [][]string{
		{"set-option", "-t", watchID, "allow-passthrough", "off"},
		{"set-option", "-t", watchID, "allow-set-clipboard", "off"},
	}
	for _, args := range optionalCmds {
		if _, stderr, err := c.run(ctx, false, args...); err != nil && !isUnsupportedTmuxOption(stderr) {
			return fmt.Errorf("configure watch mode (%s): %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr))
		}
	}
	// Upgrade already-attached legacy viewers of this session as well as
	// future viewers selected by the client-attached hook.
	sep := metadataSeparator()
	out, stderr, err := c.run(ctx, false, "list-clients", "-t", sessionID, "-F", strings.Join([]string{"#{client_name}", "#{client_readonly}", "#{client_control_mode}", "#{client_key_table}"}, sep))
	if err != nil {
		return fmt.Errorf("inspect existing viewers: %w (%s)", err, stderr)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Split(line, sep)
		if len(fields) == 4 && fields[1] == "1" && fields[2] == "0" {
			if _, stderr, err := c.run(ctx, false, "switch-client", "-c", fields[0], "-t", watchID); err != nil {
				return fmt.Errorf("upgrade viewer key table: %w (%s)", err, stderr)
			}
		}
	}
	return nil
}

// A grouped session shares the exact windows and panes, but gives watchers their
// own default key table and prefix options. tmux otherwise forces every client
// through its built-in prefix table, which loses a temporary watch table after
// cancellation. Interactive clients retain all original session options.
func (c *Client) ensureWatchSession(ctx context.Context, name, sourceID string) (string, error) {
	if target := c.watchSessionTarget(ctx, name); target != "" {
		source, _, err := c.runDirect(ctx, false, "display-message", "-p", "-t", target+":", "#{@taimux_watch_source}")
		if err == nil && strings.TrimSpace(source) == sourceID {
			return target, nil
		}
	}
	mirrorName := "~taimux-watch-" + randomSessionID()
	out, stderr, err := c.runDirect(ctx, false, "new-session", "-d", "-P", "-F", "#{session_id}", "-s", mirrorName, "-t", sourceID)
	if err != nil {
		return "", fmt.Errorf("create watch view: %w (%s)", err, stderr)
	}
	id := strings.TrimSpace(out)
	for _, args := range [][]string{
		{"set-option", "-t", id, "@taimux_watch_source", sourceID},
		{"set-option", "-t", id, "@taimux_watch_name", name},
		{"set-option", "-t", sourceID, "@taimux_watch_session", id},
	} {
		if _, stderr, err := c.runDirect(ctx, false, args...); err != nil {
			_, _, _ = c.runDirect(ctx, false, "kill-session", "-t", id)
			return "", fmt.Errorf("configure watch view: %w (%s)", err, stderr)
		}
	}
	return id, nil
}

func (c *Client) watchSessionTarget(ctx context.Context, name string) string {
	out, _, err := c.runDirect(ctx, false, "display-message", "-p", "-t", c.sessionTarget(name)+":", "#{@taimux_watch_session}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (c *Client) removeWatchSession(ctx context.Context, name string) error {
	if id := c.watchSessionTarget(ctx, name); id != "" {
		source, _, sourceErr := c.runDirect(ctx, false, "display-message", "-p", "-t", c.sessionTarget(name)+":", "#{session_id}")
		owner, stderr, ownerErr := c.runDirect(ctx, false, "display-message", "-p", "-t", id+":", "#{@taimux_watch_source}")
		if ownerErr != nil && !isNoServerError(stderr) {
			return fmt.Errorf("inspect watch view: %w (%s)", ownerErr, stderr)
		}
		if ownerErr == nil && (sourceErr != nil || strings.TrimSpace(owner) != strings.TrimSpace(source)) {
			return fmt.Errorf("watch view ownership mismatch for session %q", name)
		}
		if _, stderr, err := c.runDirect(ctx, false, "kill-session", "-t", id); err != nil && !isNoServerError(stderr) {
			return fmt.Errorf("remove watch view: %w (%s)", err, stderr)
		}
		_, _, _ = c.runDirect(ctx, false, "set-option", "-u", "-t", c.sessionTarget(name), "@taimux_watch_session")
	}
	return nil
}

func (c *Client) cleanupLegacyWatchBinding(ctx context.Context) error {
	out, stderr, err := c.run(ctx, false, "list-keys", "-T", "root")
	if err != nil {
		return fmt.Errorf("inspect legacy watch binding: %w (%s)", err, stderr)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, " C-k ") && strings.Contains(line, "detach-client -E") && strings.Contains(line, "kill-session") && strings.Contains(line, "#{session_name}") {
			_, stderr, err := c.run(ctx, false, "unbind-key", "-T", "root", "C-k")
			if err != nil {
				return fmt.Errorf("remove legacy watch binding: %w (%s)", err, stderr)
			}
		}
	}
	return nil
}

// WatcherCount returns the number of active read-only human watch clients
// attached to the named session. For native sessions it inspects both the
// session and its grouped watch view; for contained sessions it counts active
// flock-backed host watcher lockfiles.
func (c *Client) WatcherCount(ctx context.Context, name string) (int, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, fmt.Errorf("session name cannot be empty")
	}
	if !c.bound {
		b, err := c.sessionClient(ctx, name)
		if err != nil {
			return 0, err
		}
		return b.WatcherCount(ctx, name)
	}
	if c.record != nil && c.record.isContained() {
		return c.countContainedWatchers(c.record.ID)
	}
	targets := []string{c.sessionTarget(name)}
	if watchTarget := c.watchSessionTarget(ctx, name); watchTarget != "" && watchTarget != targets[0] {
		targets = append(targets, watchTarget)
	}
	sep := metadataSeparator()
	seen := make(map[string]struct{})
	for _, target := range targets {
		out, stderr, err := c.runDirect(ctx, false, "list-clients", "-t", target, "-F", strings.Join([]string{"#{client_name}", "#{client_readonly}", "#{client_control_mode}"}, sep))
		if err != nil {
			if isNoServerError(stderr) {
				continue
			}
			return 0, fmt.Errorf("inspect watch clients: %w (%s)", err, strings.TrimSpace(stderr))
		}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			parts := strings.Split(strings.TrimSpace(line), sep)
			if len(parts) >= 3 && parts[1] == "1" && parts[2] == "0" {
				seen[parts[0]] = struct{}{}
			}
		}
	}
	return len(seen), nil
}

func (c *Client) containedWatchersDir(sessionID string) (string, error) {
	nsDir, err := c.registryDir()
	if err != nil {
		return "", err
	}
	root, err := privateDirectory(filepath.Join(nsDir, "watchers"))
	if err != nil {
		return "", err
	}
	return privateDirectory(filepath.Join(root, sessionID))
}

func (c *Client) registerContainedWatcher(sessionID string) (func(), error) {
	dir, err := c.containedWatchersDir(sessionID)
	if err != nil {
		return nil, err
	}
	lockPath := filepath.Join(dir, fmt.Sprintf("%d-%s.lock", os.Getpid(), randomSessionID()[:8]))
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		_ = os.Remove(lockPath)
		return nil, err
	}
	released := false
	return func() {
		if released {
			return
		}
		released = true
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
		_ = os.Remove(lockPath)
	}, nil
}

func (c *Client) countContainedWatchers(sessionID string) (int, error) {
	nsDir, err := c.registryDir()
	if err != nil {
		return 0, err
	}
	dir := filepath.Join(nsDir, "watchers", sessionID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	count := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lock") {
			continue
		}
		p := filepath.Join(dir, entry.Name())
		f, openErr := os.OpenFile(p, os.O_RDWR, 0)
		if openErr != nil {
			continue
		}
		lockErr := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if lockErr != nil {
			if errors.Is(lockErr, unix.EWOULDBLOCK) || errors.Is(lockErr, unix.EAGAIN) {
				count++
			}
			_ = f.Close()
			continue
		}
		// Acquired lock on a stale watcher lockfile: clean it up.
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
		_ = os.Remove(p)
	}
	return count, nil
}

// CleanupWatchMode removes only this session's unused watch controls.
func (c *Client) CleanupWatchMode(ctx context.Context, name string) error {
	if !c.bound {
		b, err := c.sessionClient(ctx, name)
		if err != nil {
			return err
		}
		return b.CleanupWatchMode(ctx, name)
	}
	name = strings.TrimSpace(name)
	if name == "" || !c.HasSession(ctx, name) {
		return nil
	}
	unlock, err := c.lockRegistry(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	target := c.watchSessionTarget(ctx, name)
	if target == "" {
		target = c.sessionTarget(name)
	}
	out, stderr, err := c.run(ctx, false, "list-clients", "-t", target, "-F", "#{client_readonly}")
	if err != nil {
		return fmt.Errorf("inspect watch clients: %w (%s)", err, strings.TrimSpace(stderr))
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "1" {
			return nil
		}
	}
	id, _, err := c.run(ctx, false, "display-message", "-p", "-t", "="+name+":", "#{session_id}")
	if err != nil {
		return err
	}
	table := c.watchTable(strings.TrimSpace(id))
	if err := c.removeWatchSession(ctx, name); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"unbind-key", "-a", "-T", table},
		{"unbind-key", "-a", "-T", table + "-prefix"},
		{"set-option", "-t", strings.TrimSpace(id), "status", "off"},
	} {
		if _, stderr, err := c.run(ctx, false, args...); err != nil {
			return fmt.Errorf("clean up watch mode: %w (%s)", err, strings.TrimSpace(stderr))
		}
	}
	return nil
}

func isUnsupportedTmuxOption(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "unknown option") || strings.Contains(s, "invalid option")
}

func (c *Client) watchTable(id string) string {
	sum := sha256.Sum256([]byte(c.Socket + "\x00" + id))
	return fmt.Sprintf("taimux-watch-%x", sum[:10])
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellQuote(arg)
	}
	return strings.Join(quoted, " ")
}

// configureInteractiveHUD configures the TAIMUX INTERACTIVE status bar HUD
// (including the [C-b d] Detach hint) without altering interactive key bindings.
func (c *Client) configureInteractiveHUD(ctx context.Context, name string) error {
	hudLeft, hudRight := formatWatchHUD(c.watchProtection(), true)
	cmds := [][]string{
		{"set-option", "-t", name, "status", "on"},
		{"set-option", "-t", name, "status-style", "bg=colour235,fg=colour255"},
		{"set-option", "-t", name, "status-left-length", "100"},
		{"set-option", "-t", name, "status-right-length", "80"},
		{"set-option", "-t", name, "status-left", hudLeft},
		{"set-option", "-t", name, "status-right", hudRight},
	}
	for _, args := range cmds {
		if _, stderr, err := c.run(ctx, false, args...); err != nil {
			return fmt.Errorf("configure interactive HUD (%v): %w (%s)", args, err, strings.TrimSpace(stderr))
		}
	}
	return nil
}

// Attach connects the current terminal to the named session.
// When opts.Watch is true, the client attaches in read-only + size-locked mode with the watch HUD and Ctrl+K kill switch.
func (c *Client) Attach(ctx context.Context, opts AttachOptions) error {
	if !c.bound {
		b, err := c.sessionClient(ctx, opts.Name)
		if err != nil {
			return err
		}
		return b.Attach(ctx, opts)
	}
	if c.record != nil && c.record.isContained() {
		return c.attachContained(ctx, opts)
	}
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		return fmt.Errorf("session name cannot be empty")
	}
	if !c.HasSession(ctx, name) {
		return fmt.Errorf("session %q does not exist", name)
	}

	if err := c.cleanupLegacyWatchBinding(ctx); err != nil {
		return err
	}

	if opts.Watch {
		if err := c.ConfigureWatchMode(ctx, name); err != nil {
			return err
		}
	} else {
		if err := c.configureInteractiveHUD(ctx, name); err != nil {
			return err
		}
	}

	args := c.BuildAttachArgs(name, opts.Watch)
	cmd := exec.CommandContext(ctx, c.Binary, args...)
	cmd.Env = cleanTmuxEnv(os.Environ())
	if opts.Stdin != nil {
		cmd.Stdin = opts.Stdin
	} else {
		cmd.Stdin = os.Stdin
	}
	if opts.Stdout != nil {
		cmd.Stdout = opts.Stdout
	} else {
		cmd.Stdout = os.Stdout
	}
	if opts.Stderr != nil {
		cmd.Stderr = opts.Stderr
	} else {
		cmd.Stderr = os.Stderr
	}

	err := cmd.Run()
	if err != nil {
		if opts.Watch {
			_ = c.CleanupWatchMode(context.Background(), name)
		}
		return err
	}
	if opts.Watch {
		bgCtx := context.Background()
		if !c.HasSession(bgCtx, name) {
			if opts.Stderr != nil {
				_, _ = fmt.Fprintf(opts.Stderr, "Session %q was terminated.\n", name)
			}
			return nil
		}
		_ = c.CleanupWatchMode(bgCtx, name)
	}
	return err
}
