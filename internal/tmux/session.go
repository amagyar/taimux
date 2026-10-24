package tmux

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/adev/taimux/internal/sandbox"
)

// SessionInfo describes an active taimux session.
type SessionInfo struct {
	Name              string    `json:"name"`
	Cols              int       `json:"cols"`
	Rows              int       `json:"rows"`
	ForegroundCommand string    `json:"foreground_command"`
	CreatedAt         time.Time `json:"created_at"`
}

// StartOptions configures a new taimux session.
type StartOptions struct {
	Name          string
	Cols          int
	Rows          int
	WorkDir       string
	Command       []string
	SandboxPolicy sandbox.Policy
}

// HasSession returns true if a session with the exact given name exists on the isolated socket.
func (c *Client) HasSession(ctx context.Context, name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	// Prefix with '=' so tmux matches the exact session name rather than a prefix match.
	_, _, err := c.run(ctx, false, "has-session", "-t", "="+name)
	return err == nil
}

// Start creates a new isolated tmux session with manual window sizing and optional sandboxing.
func (c *Client) Start(ctx context.Context, opts StartOptions) (*SessionInfo, error) {
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if strings.ContainsAny(name, ":.") {
		return nil, fmt.Errorf("session name %q cannot contain ':' or '.'", name)
	}
	if c.HasSession(ctx, name) {
		return nil, fmt.Errorf("session %q already exists", name)
	}

	cols := opts.Cols
	if cols <= 0 {
		cols = 120
	}
	rows := opts.Rows
	if rows <= 0 {
		rows = 36
	}

	cmdToRun := opts.Command
	if len(cmdToRun) == 0 {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		cmdToRun = []string{shell}
	}

	if opts.SandboxPolicy.Enabled {
		wrapped, err := sandbox.Wrap(cmdToRun, opts.SandboxPolicy)
		if err != nil {
			return nil, fmt.Errorf("wrap command in sandbox: %w", err)
		}
		cmdToRun = wrapped
	}

	args := []string{
		"new-session",
		"-d",
		"-s", name,
		"-x", strconv.Itoa(cols),
		"-y", strconv.Itoa(rows),
	}
	if opts.WorkDir != "" {
		args = append(args, "-c", opts.WorkDir)
	}
	args = append(args, cmdToRun...)

	if _, stderr, err := c.run(ctx, true, args...); err != nil {
		return nil, fmt.Errorf("tmux new-session failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	// Lock window geometry to manual so attaching human clients never resize the agent viewport.
	if _, stderr, err := c.run(ctx, false, "set-option", "-w", "-t", "="+name+":", "window-size", "manual"); err != nil {
		_ = c.Kill(ctx, name)
		return nil, fmt.Errorf("tmux set window-size manual failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if _, stderr, err := c.run(ctx, false, "resize-window", "-t", "="+name+":", "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)); err != nil {
		_ = c.Kill(ctx, name)
		return nil, fmt.Errorf("tmux resize-window failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if _, stderr, err := c.run(ctx, false, "set-option", "-t", name, "history-limit", "50000"); err != nil {
		_ = c.Kill(ctx, name)
		return nil, fmt.Errorf("tmux set history-limit failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	sessions, err := c.List(ctx)
	if err == nil {
		for _, s := range sessions {
			if s.Name == name {
				return &s, nil
			}
		}
	}
	return &SessionInfo{
		Name:      name,
		Cols:      cols,
		Rows:      rows,
		CreatedAt: time.Now(),
	}, nil
}

// List returns all active sessions on the isolated taimux socket.
func (c *Client) List(ctx context.Context) ([]SessionInfo, error) {
	format := "#{session_name}\t#{window_width}\t#{window_height}\t#{pane_current_command}\t#{session_created}"
	stdout, stderr, err := c.run(ctx, false, "list-sessions", "-F", format)
	if err != nil {
		if isNoServerError(stderr) {
			return []SessionInfo{}, nil
		}
		return nil, fmt.Errorf("tmux list-sessions failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	var result []SessionInfo
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 5 {
			continue
		}
		cols, _ := strconv.Atoi(parts[1])
		rows, _ := strconv.Atoi(parts[2])
		createdSec, _ := strconv.ParseInt(parts[4], 10, 64)
		var createdAt time.Time
		if createdSec > 0 {
			createdAt = time.Unix(createdSec, 0).UTC()
		}
		result = append(result, SessionInfo{
			Name:              parts[0],
			Cols:              cols,
			Rows:              rows,
			ForegroundCommand: parts[3],
			CreatedAt:         createdAt,
		})
	}
	return result, nil
}

// Kill terminates a single named session on the isolated socket.
func (c *Client) Kill(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("session name cannot be empty")
	}
	if _, stderr, err := c.run(ctx, false, "kill-session", "-t", "="+name); err != nil {
		return fmt.Errorf("failed to kill session %q: %w (%s)", name, err, strings.TrimSpace(stderr))
	}
	return nil
}

// KillAll terminates the entire isolated tmux server and all its sessions.
func (c *Client) KillAll(ctx context.Context) error {
	_, stderr, err := c.run(ctx, false, "kill-server")
	if err != nil && !isNoServerError(stderr) {
		return fmt.Errorf("failed to kill taimux server: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return nil
}

// SetSessionOption stores a custom user option (e.g. "@taimux_record_dir") on a session's window.
func (c *Client) SetSessionOption(ctx context.Context, name, option, value string) error {
	_, stderr, err := c.run(ctx, false, "set-option", "-w", "-t", "="+name+":", option, value)
	if err != nil {
		return fmt.Errorf("tmux set-option %s failed: %w (%s)", option, err, strings.TrimSpace(stderr))
	}
	return nil
}

// GetSessionOption reads a custom user option from a session, returning "" if unset.
func (c *Client) GetSessionOption(ctx context.Context, name, option string) string {
	stdout, _, err := c.run(ctx, false, "display-message", "-p", "-t", "="+name+":", "#{"+option+"}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(stdout)
}
