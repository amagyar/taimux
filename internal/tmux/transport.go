package tmux

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// tmuxTransport abstracts tmux command execution, writable control-client lifetime,
// and private session-local file exchange across native host sockets and dedicated containers.
type tmuxTransport interface {
	Run(ctx context.Context, includeNullConfig bool, args ...string) (stdout, stderr string, err error)
	StartControlClient(ctx context.Context, target string) (stdin io.WriteCloser, ended <-chan error, errBuf *bytes.Buffer, err error)
}

func (c *Client) transport() tmuxTransport {
	if c.record != nil && c.record.isContained() {
		return &containerTransport{client: c}
	}
	return &nativeTransport{client: c}
}

type nativeTransport struct {
	client *Client
}

func (t *nativeTransport) Run(ctx context.Context, includeNullConfig bool, args ...string) (string, string, error) {
	c := t.client
	if c.record != nil && c.record.Server.PID > 0 && !c.record.Server.matches() {
		return "", "", fmt.Errorf("session server identity changed")
	}
	if c.record != nil && c.record.SocketInode != 0 {
		fi, err := os.Lstat(c.endpoint)
		if err != nil {
			return "", "", fmt.Errorf("session socket unavailable: %w", err)
		}
		stat, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || fi.Mode()&os.ModeSocket == 0 || stat.Ino != c.record.SocketInode || uint64(stat.Dev) != c.record.SocketDevice {
			return "", "", fmt.Errorf("session socket identity changed")
		}
	}

	rewritten := rewriteImmutableTargetArgs(c.record, args)
	fullArgs := append(c.baseArgs(includeNullConfig), rewritten...)
	cmd := exec.CommandContext(ctx, c.Binary, fullArgs...)
	cmd.Env = cleanTmuxEnv(os.Environ())

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func (t *nativeTransport) StartControlClient(_ context.Context, target string) (io.WriteCloser, <-chan error, *bytes.Buffer, error) {
	c := t.client
	r, w, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create control client pipe: %w", err)
	}
	ctrlArgs := append(c.baseArgs(false), "-C", "attach-session", "-t", target, "-f", "ignore-size")
	cmd := exec.Command(c.Binary, ctrlArgs...)
	cmd.Env = cleanTmuxEnv(os.Environ())
	cmd.Stdin = r
	var controlError bytes.Buffer
	cmd.Stderr = &controlError
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, nil, nil, fmt.Errorf("start control client: %w", err)
	}
	_ = r.Close()
	ended := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		_ = w.Close()
		ended <- err
	}()
	return w, ended, &controlError, nil
}

func rewriteImmutableTargetArgs(rec *sessionRecord, args []string) []string {
	out := append([]string(nil), args...)
	if rec != nil && rec.TmuxID != "" {
		for i, arg := range out {
			if arg == "-t" && i+1 < len(out) {
				target := out[i+1]
				for _, prefix := range []string{"=" + rec.Name, rec.Name} {
					if target == prefix || strings.HasPrefix(target, prefix+":") {
						out[i+1] = rec.TmuxID + strings.TrimPrefix(target, prefix)
						break
					}
				}
			}
		}
	}
	return out
}
