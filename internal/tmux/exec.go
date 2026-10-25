package tmux

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ExecOptions configures synchronous command execution in a session.
type ExecOptions struct {
	Session       string
	Command       string
	Timeout       time.Duration
	KillOnTimeout bool
}

// ExecResult holds the isolated output and exit status of an executed command.
type ExecResult struct {
	Session  string `json:"session"`
	Command  string `json:"command"`
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
	TimedOut bool   `json:"timed_out,omitempty"`
}

// ErrExecTimeout is returned when a synchronous command exceeds its timeout.
var ErrExecTimeout = errors.New("command execution timed out")

// Exec runs a shell command synchronously inside the named session's stateful shell,
// blocking via `tmux wait-for` lock/unlock signaling, and returns isolated output and the exit code.
func (c *Client) Exec(ctx context.Context, opts ExecOptions) (*ExecResult, error) {
	session := strings.TrimSpace(opts.Session)
	if session == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if !c.HasSession(ctx, session) {
		return nil, fmt.Errorf("session %q does not exist", session)
	}

	id := randomExecID()
	channel := "taimux-exec-" + id
	startMarker := fmt.Sprintf("__TAIMUX_%s_START__", id)
	endPrefix := fmt.Sprintf("__TAIMUX_%s_END:", id)

	innerPath := filepath.Join(os.TempDir(), fmt.Sprintf("taimux-inner-%s.sh", id))
	if err := os.WriteFile(innerPath, []byte(opts.Command+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write temporary inner command script: %w", err)
	}
	defer os.Remove(innerPath)

	displayCmd := strings.ReplaceAll(strings.TrimSpace(opts.Command), "\n", "; ")
	displayCmd = strings.ReplaceAll(displayCmd, "'", "'\\''")

	scriptPath := filepath.Join(os.TempDir(), fmt.Sprintf("taimux-cmd-%s.sh", id))
	wrapperContent := fmt.Sprintf(
		"HISTFILE=/dev/null; SAVEHIST=0; HISTFILESIZE=0\n"+
			"printf '\\033[1A\\r\\033[2K$ %%s\\n__TAIMUX_%%s_START__\\n' '%s' '%s'\n"+
			". '%s'\n"+
			"__taimux_ec=$?\n"+
			"printf '\\n__TAIMUX_%%s_END:%%d__\\n' '%s' \"$__taimux_ec\"\n"+
			"'%s' -L '%s' wait-for -U '%s'\n",
		displayCmd, id, innerPath, id, c.Binary, c.Socket, channel,
	)
	if err := os.WriteFile(scriptPath, []byte(wrapperContent), 0o600); err != nil {
		return nil, fmt.Errorf("write temporary command script: %w", err)
	}
	defer os.Remove(scriptPath)

	// 1. Pre-lock the wait-for channel before dispatching the command so fast commands never race.
	if _, stderr, err := c.run(ctx, false, "wait-for", "-L", channel); err != nil {
		return nil, fmt.Errorf("tmux wait-for -L setup failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	defer func() {
		// Ensure channel is unlocked on cleanup.
		_, _, _ = c.run(context.Background(), false, "wait-for", "-U", channel)
	}()

	// 2. Source the wrapper script with a leading space so shell history ignores the invocation,
	// while keeping all boilerplate inside the script instead of cluttering the terminal prompt.
	shellLine := fmt.Sprintf(" . '%s'", scriptPath)

	if stderr, err := c.sendKeys(ctx, session, "-l", shellLine); err != nil {
		return nil, fmt.Errorf("tmux send-keys failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if stderr, err := c.sendKeys(ctx, session, "Enter"); err != nil {
		return nil, fmt.Errorf("tmux send-keys Enter failed: %w (%s)", err, strings.TrimSpace(stderr))
	}

	// 3. Block until the shell command unlocks the channel or timeout expires.
	waitCtx := ctx
	var cancel context.CancelFunc
	if opts.Timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	_, _, waitErr := c.run(waitCtx, false, "wait-for", "-L", channel)
	if waitErr != nil && errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		if opts.KillOnTimeout {
			_, _ = c.sendKeys(context.Background(), session, "C-c")
			time.Sleep(50 * time.Millisecond)
		}
		raw, _ := c.captureScrollback(context.Background(), session)
		partial := extractPartialOutput(raw, startMarker)
		return &ExecResult{
			Session:  session,
			Command:  opts.Command,
			Output:   partial,
			ExitCode: -1,
			TimedOut: true,
		}, fmt.Errorf("%w after %s", ErrExecTimeout, opts.Timeout)
	} else if waitErr != nil {
		return nil, fmt.Errorf("waiting for command completion failed: %w", waitErr)
	}

	// 4. Capture scrollback and isolate output between startMarker and endPrefix.
	endRegex := regexp.MustCompile(`^` + regexp.QuoteMeta(endPrefix) + `(-?\d+)__\s*$`)
	var (
		output   string
		exitCode int
		found    bool
	)
	for attempt := 0; attempt < 10; attempt++ {
		raw, err := c.captureScrollback(ctx, session)
		if err != nil {
			return nil, err
		}
		output, exitCode, found = extractMarkedOutput(raw, startMarker, endRegex)
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !found {
		return nil, fmt.Errorf("command completed signal received but boundary markers not found in scrollback")
	}

	return &ExecResult{
		Session:  session,
		Command:  opts.Command,
		Output:   output,
		ExitCode: exitCode,
	}, nil
}

func (c *Client) captureScrollback(ctx context.Context, session string) (string, error) {
	targetPane := "=" + session + ":"
	stdout, stderr, err := c.run(ctx, false, "capture-pane", "-p", "-J", "-S", "-50000", "-t", targetPane)
	if err != nil {
		return "", fmt.Errorf("tmux capture-pane failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return stdout, nil
}

func extractMarkedOutput(raw string, startMarker string, endRegex *regexp.Regexp) (string, int, bool) {
	lines := strings.Split(raw, "\n")
	startIdx := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == startMarker {
			startIdx = i
			break
		}
	}
	if startIdx == -1 {
		return "", 0, false
	}

	for j := startIdx + 1; j < len(lines); j++ {
		if m := endRegex.FindStringSubmatch(strings.TrimSpace(lines[j])); len(m) == 2 {
			code, _ := strconv.Atoi(m[1])
			bodyLines := lines[startIdx+1 : j]
			// Trim trailing empty line added by the leading \n before the end marker.
			if len(bodyLines) > 0 && bodyLines[len(bodyLines)-1] == "" {
				bodyLines = bodyLines[:len(bodyLines)-1]
			}
			return strings.Join(bodyLines, "\n"), code, true
		}
	}
	return "", 0, false
}

func extractPartialOutput(raw string, startMarker string) string {
	lines := strings.Split(raw, "\n")
	startIdx := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == startMarker {
			startIdx = i
			break
		}
	}
	if startIdx == -1 || startIdx+1 >= len(lines) {
		return ""
	}
	body := strings.TrimRight(strings.Join(lines[startIdx+1:], "\n"), "\n ")
	return body
}

func randomExecID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
