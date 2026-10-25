package tmux

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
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
	target := "=" + strings.TrimSpace(name)
	args := append(c.baseArgs(false), "attach-session", "-t", target)
	if watch {
		args = append(args, "-r", "-f", "read-only,ignore-size")
	} else {
		args = append(args, "-f", "ignore-size")
	}
	return args
}

// ConfigureWatchMode configures the status bar HUD and emergency Ctrl+K kill switch on the session.
func (c *Client) ConfigureWatchMode(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("session name cannot be empty")
	}

	hudLeft := "#{?client_readonly,#[bg=colour196]#[fg=colour255]#[bold] TAIMUX WATCH #[default] #[fg=colour51]#{session_name}#[default] ,#[bg=colour28]#[fg=colour255]#[bold] TAIMUX INTERACTIVE #[default] #[fg=colour51]#{session_name}#[default] }"
	hudRight := "#{?client_readonly, #[fg=colour226][C-b d] Detach#[default] | #[fg=colour196]#[bold][C-k] EMERGENCY KILL , #[fg=colour226][C-b d] Detach#[default] }"
	// Use #{session_name} so C-k always kills the session of whichever watch client pressed Ctrl+K,
	// even when multiple sessions are being watched simultaneously.
	killCmd := fmt.Sprintf("'%s' -L '%s' kill-session -t '=#{session_name}'", c.Binary, c.Socket)

	cmds := [][]string{
		{"set-option", "-t", name, "status", "on"},
		{"set-option", "-t", name, "status-style", "bg=colour235,fg=colour255"},
		{"set-option", "-t", name, "status-left-length", "80"},
		{"set-option", "-t", name, "status-right-length", "80"},
		{"set-option", "-t", name, "status-left", hudLeft},
		{"set-option", "-t", name, "status-right", hudRight},
		// In tmux read-only mode (-r), only `detach-client` and `switch-client` bindings are permitted.
		// Using `detach-client -E` allows a read-only watch client to immediately detach and kill its session.
		{"bind-key", "-T", "root", "C-k", "detach-client", "-E", killCmd},
	}

	for _, args := range cmds {
		if _, stderr, err := c.run(ctx, false, args...); err != nil {
			return fmt.Errorf("configure watch mode (%s): %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr))
		}
	}
	return nil
}

// hasReadOnlyWatchers returns true if any read-only human watch client is still attached on the server.
func (c *Client) hasReadOnlyWatchers(ctx context.Context) bool {
	out, _, err := c.run(ctx, false, "list-clients", "-F", "#{client_readonly}\t#{client_control_mode}")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.Split(strings.TrimSpace(line), "\t")
		if len(parts) >= 2 && parts[0] == "1" && parts[1] == "0" {
			return true
		}
	}
	return false
}

// CleanupWatchMode unbinds the emergency Ctrl+K kill switch from the root keytable
// (when no other read-only watch clients remain attached) and hides the watch status HUD
// when a watch client detaches without killing the session.
func (c *Client) CleanupWatchMode(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if !c.hasReadOnlyWatchers(ctx) {
		_, _, _ = c.run(ctx, false, "unbind-key", "-T", "root", "C-k")
	}
	if name != "" && c.HasSession(ctx, name) {
		if _, stderr, err := c.run(ctx, false, "set-option", "-t", name, "status", "off"); err != nil {
			return fmt.Errorf("cleanup watch mode status: %w (%s)", err, strings.TrimSpace(stderr))
		}
	}
	return nil
}

// Attach connects the current terminal to the named session.
// When opts.Watch is true, the client attaches in read-only + size-locked mode with the watch HUD and Ctrl+K kill switch.
func (c *Client) Attach(ctx context.Context, opts AttachOptions) error {
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		return fmt.Errorf("session name cannot be empty")
	}
	if !c.HasSession(ctx, name) {
		return fmt.Errorf("session %q does not exist", name)
	}

	if opts.Watch {
		if err := c.ConfigureWatchMode(ctx, name); err != nil {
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
	if opts.Watch {
		bgCtx := context.Background()
		if !c.HasSession(bgCtx, name) {
			if !c.hasReadOnlyWatchers(bgCtx) {
				_, _, _ = c.run(bgCtx, false, "unbind-key", "-T", "root", "C-k")
			}
			if opts.Stderr != nil {
				_, _ = fmt.Fprintf(opts.Stderr, "Session %q was terminated.\n", name)
			}
			return nil
		}
		_ = c.CleanupWatchMode(bgCtx, name)
	}
	return err
}
