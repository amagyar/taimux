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
	target := "=" + name

	hudLeft := "#{?client_readonly,#[bg=colour196]#[fg=colour255]#[bold] TAIMUX WATCH #[default] #[fg=colour51]#{session_name}#[default] ,#[bg=colour28]#[fg=colour255]#[bold] TAIMUX INTERACTIVE #[default] #[fg=colour51]#{session_name}#[default] }"
	hudRight := "#{?client_readonly, #[fg=colour226][C-b d] Detach#[default] | #[fg=colour196]#[bold][C-k] EMERGENCY KILL , #[fg=colour226][C-b d] Detach#[default] }"
	killCmd := fmt.Sprintf("'%s' -L '%s' kill-session -t '%s'", c.Binary, c.Socket, target)

	cmds := [][]string{
		{"set-option", "-t", name, "status", "on"},
		{"set-option", "-t", name, "status-style", "bg=colour235,fg=colour255"},
		{"set-option", "-t", name, "status-left-length", "80"},
		{"set-option", "-t", name, "status-right-length", "80"},
		{"set-option", "-t", name, "status-left", hudLeft},
		{"set-option", "-t", name, "status-right", hudRight},
		// In tmux read-only mode (-r), only `detach-client` and `switch-client` bindings are permitted.
		// Using `detach-client -E` allows a read-only watch client to immediately detach and kill the session.
		{"bind-key", "-T", "root", "C-k", "detach-client", "-E", killCmd},
	}

	for _, args := range cmds {
		if _, stderr, err := c.run(ctx, false, args...); err != nil {
			return fmt.Errorf("configure watch mode (%s): %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr))
		}
	}
	return nil
}

// CleanupWatchMode unbinds the emergency Ctrl+K kill switch from the root keytable
// and hides the watch status HUD when a watch client detaches without killing the session.
func (c *Client) CleanupWatchMode(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	_, _, _ = c.run(ctx, false, "unbind-key", "-T", "root", "C-k")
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
		if !c.HasSession(ctx, name) {
			_, _, _ = c.run(context.Background(), false, "unbind-key", "-T", "root", "C-k")
			if opts.Stderr != nil {
				_, _ = fmt.Fprintf(opts.Stderr, "Session %q was terminated.\n", name)
			}
			return nil
		}
		_ = c.CleanupWatchMode(context.Background(), name)
	}
	return err
}
