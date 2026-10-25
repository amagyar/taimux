package tmux

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Client manages interactions with an isolated tmux server socket.
type Client struct {
	Binary string
	Socket string
}

// NewClient creates a new isolated tmux Client using the configured binary (or $PATH) and socket name.
func NewClient(configuredBinary string, socket string) (*Client, error) {
	bin, _, err := ResolveBinary(configuredBinary)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(socket) == "" {
		socket = "taimux"
	}
	return &Client{
		Binary: bin,
		Socket: socket,
	}, nil
}

var versionRegex = regexp.MustCompile(`(\d+)\.(\d+)`)

// ResolveBinary finds the tmux executable and verifies its version is >= 3.2.
func ResolveBinary(configuredPath string) (string, string, error) {
	candidate := strings.TrimSpace(configuredPath)
	if candidate == "" {
		found, err := exec.LookPath("tmux")
		if err != nil {
			return "", "", fmt.Errorf("tmux binary not found in $PATH: %w", err)
		}
		candidate = found
	} else {
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			return "", "", fmt.Errorf("configured tmux binary %q is not accessible: %w", candidate, err)
		}
	}

	out, err := exec.Command(candidate, "-V").CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("failed to run %q -V: %w (%s)", candidate, err, strings.TrimSpace(string(out)))
	}
	verStr := strings.TrimSpace(string(out))
	if err := CheckVersionString(verStr); err != nil {
		return "", verStr, err
	}
	return candidate, verStr, nil
}

// CheckVersionString parses a `tmux -V` output string and verifies it is >= 3.2.
func CheckVersionString(verStr string) error {
	m := versionRegex.FindStringSubmatch(verStr)
	if len(m) < 3 {
		return fmt.Errorf("unable to parse tmux version from %q (requires >= 3.2)", verStr)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 3 || (major == 3 && minor < 2) {
		return fmt.Errorf("unsupported tmux version %q: taimux requires tmux >= 3.2", verStr)
	}
	return nil
}

// baseArgs returns the isolated socket arguments for tmux.
func (c *Client) baseArgs(includeNullConfig bool) []string {
	args := []string{"-L", c.Socket}
	if includeNullConfig {
		args = append(args, "-f", "/dev/null")
	}
	return args
}

// run executes a tmux command on the isolated socket and returns stdout, stderr, and error.
func (c *Client) run(ctx context.Context, includeNullConfig bool, args ...string) (string, string, error) {
	fullArgs := append(c.baseArgs(includeNullConfig), args...)
	cmd := exec.CommandContext(ctx, c.Binary, fullArgs...)
	cmd.Env = cleanTmuxEnv(os.Environ())

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// cleanTmuxEnv strips inherited TMUX variables so nested calls don't target the outer server.
func cleanTmuxEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func isNoServerError(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "no server running") ||
		strings.Contains(s, "no such file or directory") ||
		strings.Contains(s, "no current client") ||
		strings.Contains(s, "can't find session")
}

// findWritableClient inspects clients attached to session and returns a writable client_name (if any),
// preferring a control-mode client.
func (c *Client) findWritableClient(ctx context.Context, session string) (string, error) {
	out, stderr, err := c.run(ctx, false, "list-clients", "-t", "="+session, "-F", "#{client_name}\t#{client_readonly}\t#{client_control_mode}")
	if err != nil {
		return "", fmt.Errorf("tmux list-clients failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	var writableControl, fallbackWritable string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		readonly := strings.TrimSpace(parts[1]) == "1"
		control := len(parts) >= 3 && strings.TrimSpace(parts[2]) == "1"
		if readonly {
			continue
		}
		if control && writableControl == "" {
			writableControl = name
		} else if fallbackWritable == "" {
			fallbackWritable = name
		}
	}
	if writableControl != "" {
		return writableControl, nil
	}
	return fallbackWritable, nil
}

// ensureWritableClient guarantees that a hidden writable control-mode client (-C -f ignore-size)
// is attached to the session and returns its client name. The control client holds the write end
// of its own stdin pipe on fd 2 so it stays open across CLI invocations and exits automatically
// when the session is destroyed.
func (c *Client) ensureWritableClient(ctx context.Context, session string) (string, error) {
	if writable, err := c.findWritableClient(ctx, session); err == nil && writable != "" {
		return writable, nil
	}

	r, w, err := os.Pipe()
	if err != nil {
		return "", fmt.Errorf("create control client pipe: %w", err)
	}
	ctrlArgs := append(c.baseArgs(false), "-C", "attach-session", "-t", "="+session, "-f", "ignore-size")
	cmd := exec.Command(c.Binary, ctrlArgs...)
	cmd.Env = cleanTmuxEnv(os.Environ())
	cmd.Stdin = r
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return "", fmt.Errorf("start control client: %w", err)
	}
	_ = r.Close()
	_ = w.Close()
	go func() {
		_ = cmd.Wait()
	}()

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if writable, err := c.findWritableClient(ctx, session); err == nil && writable != "" {
			return writable, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return "", fmt.Errorf("timed out waiting for control client to attach to session %q", session)
}

// sendKeys dispatches `tmux send-keys` to the target session's active pane, explicitly
// passing a writable client (-c) so attached read-only watch clients never cause tmux
// to reject the command with "client is read-only".
func (c *Client) sendKeys(ctx context.Context, session string, keyArgs ...string) (string, error) {
	targetPane := "=" + session + ":"
	writableClient, _ := c.ensureWritableClient(ctx, session)
	args := []string{"send-keys"}
	if writableClient != "" {
		args = append(args, "-c", writableClient)
	}
	args = append(args, "-t", targetPane)
	args = append(args, keyArgs...)
	_, stderr, err := c.run(ctx, false, args...)
	return stderr, err
}
