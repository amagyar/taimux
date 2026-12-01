package tmux

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// RuntimePane resolves pane resources from a registered session, never a
// caller-supplied endpoint or process ID. ExchangeDir is writable in its policy.
type RuntimePane struct {
	Session      SessionInfo
	ExchangeDir  string
	PaneID       string
	ShellPID     int
	Command      string
	StartCommand string
}

func (c *Client) RuntimePane(ctx context.Context, name string) (*RuntimePane, error) {
	info, err := c.Session(ctx, name)
	if err != nil {
		return nil, err
	}
	b, err := c.sessionClient(ctx, name)
	if err != nil {
		return nil, err
	}
	sep := metadataSeparator()
	out, stderr, err := b.runDirect(ctx, false, "display-message", "-p", "-t", "="+name+":", strings.Join([]string{"#{pane_id}", "#{pane_pid}", "#{pane_current_command}", "#{pane_start_command}"}, sep))
	if err != nil {
		return nil, fmt.Errorf("resolve managed pane: %w (%s)", err, stderr)
	}
	parts := strings.SplitN(strings.TrimRight(out, "\r\n"), sep, 4)
	if len(parts) != 4 {
		return nil, fmt.Errorf("invalid pane identity")
	}
	pid, err := strconv.Atoi(parts[1])
	if err != nil {
		return nil, err
	}
	base, err := c.registryDir()
	if err != nil {
		return nil, err
	}
	base = filepath.Join(base, "exchange")
	if b.record != nil && b.record.Protected {
		base = b.record.RunDir
	}
	dir, err := privateDirectory(filepath.Join(base, info.ID))
	if err != nil {
		return nil, err
	}
	return &RuntimePane{Session: *info, ExchangeDir: dir, PaneID: parts[0], ShellPID: pid, Command: parts[2], StartCommand: parts[3]}, nil
}

// PipeOutput attaches a raw output tap inside the verified server's policy.
func (c *Client) PipeOutput(ctx context.Context, name, command string) error {
	_, stderr, err := c.run(ctx, false, "pipe-pane", "-O", "-t", "="+name+":", command)
	if err != nil {
		return fmt.Errorf("attach pane output tap: %w (%s)", err, stderr)
	}
	return nil
}

func (c *Client) HasOutputTap(ctx context.Context, name string) bool {
	out, _, err := c.run(ctx, false, "display-message", "-p", "-t", "="+name+":", "#{pane_pipe}")
	return err == nil && strings.TrimSpace(out) == "1"
}

// StopForeground is the hard stored-output budget guard. Unlike ordinary job
// cancellation it sends SIGKILL, solely to the verified pane's foreground group
// and from inside that server's own PID namespace and sandbox policy.
func (c *Client) StopForeground(ctx context.Context, name, paneID, ackPath, nonce string) error {
	b, err := c.Bind(ctx, name)
	if err != nil {
		return err
	}
	sep := metadataSeparator()
	out, stderr, err := b.runDirect(ctx, false, "display-message", "-p", "-t", paneID, "#{session_id}"+sep+"#{pane_pid}")
	if err != nil {
		return fmt.Errorf("inspect output-limited pane: %w (%s)", err, stderr)
	}
	parts := strings.Split(strings.TrimSpace(out), sep)
	if len(parts) != 2 {
		return fmt.Errorf("invalid output-limited pane identity")
	}
	expected, _, err := b.runDirect(ctx, false, "display-message", "-p", "-t", "="+name, "#{session_id}")
	if err != nil {
		return err
	}
	if parts[0] != strings.TrimSpace(expected) {
		return fmt.Errorf("pane belongs to a different session")
	}
	pid, err := strconv.Atoi(parts[1])
	if err != nil || pid <= 1 {
		return fmt.Errorf("invalid managed pane PID")
	}
	script := fmt.Sprintf("set -- $(/bin/ps -o tpgid= -p %d); [ \"$#\" -eq 1 ] || exit 1; case \"$1\" in ''|*[!0-9]*|0|1) exit 1;; esac; /bin/kill -KILL -- \"-$1\"; __taimux_stop=$?; printf '%%s %%s\\n' %s \"$__taimux_stop\" > %s", pid, shellQuote(nonce), shellQuote(ackPath))
	if _, stderr, err = b.runDirect(ctx, false, "run-shell", "-t", paneID, script); err != nil {
		return fmt.Errorf("stop output-limited job: %w (%s)", err, stderr)
	}
	return nil
}
