package tmux

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
)

// SessionInfo describes an active taimux session.
type SessionInfo struct {
	Name              string    `json:"name"`
	Cols              int       `json:"cols"`
	Rows              int       `json:"rows"`
	ForegroundCommand string    `json:"foreground_command"`
	CreatedAt         time.Time `json:"created_at"`
	ID                string    `json:"id,omitempty"`
	Protection        string    `json:"protection"`
	ExecutionMode     string    `json:"execution_mode,omitempty"`
	CleanupScope      string    `json:"cleanup_scope,omitempty"`
	PolicyVersion     int       `json:"policy_version,omitempty"`
	RecordingRunID    string    `json:"recording_run_id,omitempty"`
	RecordingDir      string    `json:"recording_dir,omitempty"`
	PaneDead          bool      `json:"pane_dead,omitempty"`
	ExitCode          *int      `json:"exit_code,omitempty"`
	Watchers          int       `json:"watchers"`
	RequireWatcher    bool      `json:"require_watcher,omitempty"`
}

// StartOptions configures a new taimux session.
type StartOptions struct {
	Name          string
	Cols          int
	Rows          int
	WorkDir       string
	Command       []string
	Keep           bool
	RequireWatcher bool
	SandboxPolicy  sandbox.Policy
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
func (c *Client) startPane(ctx context.Context, opts StartOptions) (*SessionInfo, error) {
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

	args := []string{
		"new-session",
		"-d",
		"-s", name,
		"-x", strconv.Itoa(cols),
		"-y", strconv.Itoa(rows),
		"-e", "HISTFILE=/dev/null",
		"-e", "SAVEHIST=0",
		"-e", "HISTFILESIZE=0",
		"-e", "HISTCONTROL=ignorespace:ignoreboth",
	}
	if !(c.record != nil && c.record.isContained()) && len(cmdToRun) > 0 && filepath.Base(cmdToRun[0]) == "zsh" {
		var shimDir string
		if c.record != nil && c.record.Protected {
			shimDir = filepath.Join(c.record.RunDir, "zdotdir")
		} else {
			var (
				root string
				err  error
			)
			if c.stateDirectory != "" {
				root, err = privateDirectory(c.stateDirectory)
			} else {
				root, err = stateRoot()
			}
			if err != nil {
				return nil, fmt.Errorf("prepare zsh bootstrap state root: %w", err)
			}
			shimDir = filepath.Join(root, "zdotdir")
		}
		zdotdir, err := ensureZshNoHistoryShimAt(shimDir)
		if err != nil {
			return nil, fmt.Errorf("prepare zsh bootstrap shim: %w", err)
		}
		origZdotdir := os.Getenv("ZDOTDIR")
		if origZdotdir == "" {
			origZdotdir = os.Getenv("HOME")
		}
		args = append(args,
			"-e", "TAIMUX_ORIG_ZDOTDIR="+origZdotdir,
			"-e", "ZDOTDIR="+zdotdir,
		)
	}
	if opts.WorkDir != "" {
		args = append(args, "-c", opts.WorkDir)
	}
	args = append(args, cmdToRun...)
	if opts.Keep {
		args = append(args,
			";", "set-option", "-w", "-t", "="+name+":", "remain-on-exit", "on",
			";", "set-option", "-w", "-t", "="+name+":", "remain-on-exit-format", "",
		)
	}

	if _, stderr, err := c.run(ctx, true, args...); err != nil {
		return nil, fmt.Errorf("tmux new-session failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	// Lock window geometry to manual so attaching human clients never resize the agent viewport.
	if _, stderr, err := c.run(ctx, false, "set-option", "-w", "-t", "="+name+":", "window-size", "manual"); err != nil {
		_, _, _ = c.runDirect(ctx, false, "kill-session", "-t", "="+name)
		return nil, fmt.Errorf("tmux set window-size manual failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if _, stderr, err := c.run(ctx, false, "resize-window", "-t", "="+name+":", "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)); err != nil {
		_, _, _ = c.runDirect(ctx, false, "kill-session", "-t", "="+name)
		return nil, fmt.Errorf("tmux resize-window failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if _, stderr, err := c.run(ctx, false, "set-option", "-t", name, "history-limit", "50000"); err != nil {
		_, _, _ = c.runDirect(ctx, false, "kill-session", "-t", "="+name)
		return nil, fmt.Errorf("tmux set history-limit failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	// Attach a hidden writable control-mode client (-C -f ignore-size) owned by taimux so
	// send-keys continues to work even when a human attaches in read-only watch mode (-r).
	if _, err := c.ensureWritableClient(ctx, name); err != nil {
		_, _, _ = c.runDirect(ctx, false, "kill-session", "-t", "="+name)
		return nil, fmt.Errorf("tmux attach control client failed: %w", err)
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
func (c *Client) listRaw(ctx context.Context) ([]SessionInfo, error) {
	sep := metadataSeparator()
	format := strings.Join([]string{
		"#{session_name}",
		"#{window_width}",
		"#{window_height}",
		"#{pane_current_command}",
		"#{session_created}",
		"#{@taimux_watch_source}",
		"#{pane_dead}",
		"#{pane_dead_status}",
	}, sep)
	stdout, stderr, err := c.run(ctx, false, "list-sessions", "-F", format)
	if err != nil {
		if isNoServerError(stderr) {
			return []SessionInfo{}, nil
		}
		return nil, fmt.Errorf("tmux list-sessions failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	result := make([]SessionInfo, 0)
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, sep)
		if len(parts) < 6 || parts[5] != "" {
			continue
		}
		cols, _ := strconv.Atoi(parts[1])
		rows, _ := strconv.Atoi(parts[2])
		createdSec, _ := strconv.ParseInt(parts[4], 10, 64)
		var createdAt time.Time
		if createdSec > 0 {
			createdAt = time.Unix(createdSec, 0).UTC()
		}
		var paneDead bool
		var exitCode *int
		if len(parts) >= 8 {
			paneDead, exitCode = parsePaneDead(parts[6], parts[7])
		}
		result = append(result, SessionInfo{
			Name:              parts[0],
			Cols:              cols,
			Rows:              rows,
			ForegroundCommand: parts[3],
			CreatedAt:         createdAt,
			PaneDead:          paneDead,
			ExitCode:          exitCode,
		})
	}
	return result, nil
}

func parsePaneDead(deadStr, statusStr string) (bool, *int) {
	if strings.TrimSpace(deadStr) != "1" {
		return false, nil
	}
	s := strings.TrimSpace(statusStr)
	if s == "" {
		return true, nil
	}
	code, err := strconv.Atoi(s)
	if err != nil {
		return true, nil
	}
	return true, &code
}

// Kill terminates a single named session on the isolated socket.
// ensureZshNoHistoryShim creates a lightweight ZDOTDIR shim that sources the user's real
// zsh startup files (preserving PATH, aliases, and tools) and then disables history file
// persistence so taimux sessions never pollute ~/.zsh_history.
func ensureZshNoHistoryShim() (string, error) {
	root, err := stateRoot()
	if err != nil {
		return "", err
	}
	return ensureZshNoHistoryShimAt(filepath.Join(root, "zdotdir"))
}

func ensureZshNoHistoryShimAt(dir string) (string, error) {
	verifiedDir, err := privateDirectory(dir)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(verifiedDir)
	if err != nil {
		return "", err
	}
	defer root.Close()

	files := map[string]string{
		".zshenv": `if [ -n "$TAIMUX_ORIG_ZDOTDIR" ] && [ -f "$TAIMUX_ORIG_ZDOTDIR/.zshenv" ]; then
  ZDOTDIR="$TAIMUX_ORIG_ZDOTDIR" . "$TAIMUX_ORIG_ZDOTDIR/.zshenv"
elif [ -f "$HOME/.zshenv" ]; then
  . "$HOME/.zshenv"
fi
`,
		".zprofile": `if [ -n "$TAIMUX_ORIG_ZDOTDIR" ] && [ -f "$TAIMUX_ORIG_ZDOTDIR/.zprofile" ]; then
  ZDOTDIR="$TAIMUX_ORIG_ZDOTDIR" . "$TAIMUX_ORIG_ZDOTDIR/.zprofile"
elif [ -f "$HOME/.zprofile" ]; then
  . "$HOME/.zprofile"
fi
`,
		".zshrc": `if [ -n "$TAIMUX_ORIG_ZDOTDIR" ] && [ -f "$TAIMUX_ORIG_ZDOTDIR/.zshrc" ]; then
  ZDOTDIR="$TAIMUX_ORIG_ZDOTDIR" . "$TAIMUX_ORIG_ZDOTDIR/.zshrc"
elif [ -f "$HOME/.zshrc" ]; then
  . "$HOME/.zshrc"
fi
HISTFILE=/dev/null
SAVEHIST=0
fc -p /dev/null 1000 0 2>/dev/null || true
setopt HIST_IGNORE_SPACE NO_SHARE_HISTORY NO_INC_APPEND_HISTORY NO_INC_APPEND_HISTORY_TIME 2>/dev/null || true
`,
		".zlogin": `if [ -n "$TAIMUX_ORIG_ZDOTDIR" ] && [ -f "$TAIMUX_ORIG_ZDOTDIR/.zlogin" ]; then
  ZDOTDIR="$TAIMUX_ORIG_ZDOTDIR" . "$TAIMUX_ORIG_ZDOTDIR/.zlogin"
elif [ -f "$HOME/.zlogin" ]; then
  . "$HOME/.zlogin"
fi
HISTFILE=/dev/null
SAVEHIST=0
`,
	}
	for name, content := range files {
		if fi, statErr := root.Lstat(name); statErr == nil {
			if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
				return "", fmt.Errorf("unsafe zsh shim file %q: must be a regular file", name)
			}
		} else if !os.IsNotExist(statErr) {
			return "", statErr
		}
		tmpName := fmt.Sprintf(".%s.tmp-%d", name, time.Now().UnixNano())
		f, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return "", err
		}
		if _, err := f.Write([]byte(content)); err != nil {
			_ = f.Close()
			_ = root.Remove(tmpName)
			return "", err
		}
		if err := f.Close(); err != nil {
			_ = root.Remove(tmpName)
			return "", err
		}
		if err := root.Rename(tmpName, name); err != nil {
			_ = root.Remove(tmpName)
			return "", err
		}
	}
	return verifiedDir, nil
}

// KillAll terminates the entire isolated tmux server and all its sessions.
// SetSessionOption stores a custom user option (e.g. "@taimux_tag") on a session's window.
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

// Resize explicitly updates a session's manual viewport dimensions while keeping window-size manual.
func (c *Client) Resize(ctx context.Context, name string, cols, rows int) (*SessionInfo, error) {
	if !c.bound {
		b, err := c.sessionClient(ctx, name)
		if err != nil {
			return nil, err
		}
		return b.Resize(ctx, name, cols, rows)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if cols < 1 || cols > 1000 || rows < 1 || rows > 500 {
		return nil, fmt.Errorf("viewport dimensions must be within cols 1..1000 and rows 1..500 (got %dx%d)", cols, rows)
	}
	if !c.HasSession(ctx, name) {
		return nil, fmt.Errorf("session %q does not exist", name)
	}
	target := "=" + name + ":"
	if _, stderr, err := c.run(ctx, false, "set-option", "-w", "-t", target, "window-size", "manual"); err != nil {
		return nil, fmt.Errorf("tmux set window-size manual failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if _, stderr, err := c.run(ctx, false, "resize-window", "-t", target, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)); err != nil {
		return nil, fmt.Errorf("tmux resize-window failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if info, err := c.Session(ctx, name); err == nil && info != nil {
		return info, nil
	}
	return &SessionInfo{Name: name, Cols: cols, Rows: rows}, nil
}
