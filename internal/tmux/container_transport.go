package tmux

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"

	"github.com/amagyar/taimux/internal/sandbox"
)

type containerTransport struct {
	client *Client
}

func (t *containerTransport) adapter() (*sandbox.EngineAdapter, error) {
	c := t.client
	if c.record == nil || c.record.Runtime == nil {
		return nil, fmt.Errorf("missing container runtime ownership record")
	}
	if c.containerAdapter != nil {
		return c.containerAdapter, nil
	}
	return sandbox.NewEngineAdapter(c.record.Runtime.Engine, "", nil), nil
}

func (t *containerTransport) containerTmuxArgs(includeNullConfig bool, args ...string) []string {
	c := t.client
	rt := c.record.Runtime
	tmuxArgs := []string{"tmux", "-S", rt.SocketPath}
	if c.record.TmuxID != "" {
		tmuxArgs = append(tmuxArgs, "-N")
	}
	if includeNullConfig {
		tmuxArgs = append(tmuxArgs, "-f", "/dev/null")
	}
	tmuxArgs = append(tmuxArgs, rewriteImmutableTargetArgs(c.record, args)...)
	return tmuxArgs
}

func (t *containerTransport) Run(ctx context.Context, includeNullConfig bool, args ...string) (string, string, error) {
	adapter, err := t.adapter()
	if err != nil {
		return "", "", err
	}
	rt := t.client.record.Runtime
	execArgs := append([]string{"exec", rt.ContainerID}, t.containerTmuxArgs(includeNullConfig, args...)...)
	return adapter.Run(ctx, execArgs...)
}

func (t *containerTransport) StartControlClient(_ context.Context, target string) (io.WriteCloser, <-chan error, *bytes.Buffer, error) {
	adapter, err := t.adapter()
	if err != nil {
		return nil, nil, nil, err
	}
	rt := t.client.record.Runtime
	bin := adapter.Binary
	if bin == "" {
		found, lookErr := exec.LookPath(adapter.Engine)
		if lookErr != nil {
			return nil, nil, nil, fmt.Errorf("resolve container engine %q: %w", adapter.Engine, lookErr)
		}
		bin = found
	}

	r, w, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create container control client pipe: %w", err)
	}
	execArgs := []string{"exec", "-i", rt.ContainerID}
	execArgs = append(execArgs, t.containerTmuxArgs(false, "-C", "attach-session", "-t", target, "-f", "ignore-size")...)
	cmd := exec.Command(bin, execArgs...)
	cmd.Stdin = r
	var controlError bytes.Buffer
	cmd.Stderr = &controlError
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, nil, nil, fmt.Errorf("start contained control client: %w", err)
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

// WritePrivateFile writes a private file under /run/taimux inside the owned container
// over engine exec stdin (no host mounts, no shell interpolation of file content).
func (t *containerTransport) WritePrivateFile(ctx context.Context, relPath string, data []byte) (string, error) {
	adapter, err := t.adapter()
	if err != nil {
		return "", err
	}
	rt := t.client.record.Runtime
	guestPath := path.Join(sandbox.ContainerRuntimeDir, strings.TrimLeft(relPath, "/"))
	if !strings.HasPrefix(guestPath, sandbox.ContainerRuntimeDir+"/") {
		return "", fmt.Errorf("invalid container private file path %q", relPath)
	}
	bin := adapter.Binary
	if bin == "" {
		found, lookErr := exec.LookPath(adapter.Engine)
		if lookErr != nil {
			return "", fmt.Errorf("resolve container engine %q: %w", adapter.Engine, lookErr)
		}
		bin = found
	}
	cmd := exec.CommandContext(ctx, bin, "exec", "-i", rt.ContainerID, "/bin/sh", "-c",
		`umask 077 && mkdir -p "$(dirname "$1")" && cat > "$1"`, "taimux-write", guestPath)
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("write container private file %s: %w (%s)", guestPath, err, strings.TrimSpace(stderr.String()))
	}
	return guestPath, nil
}

// ReadPrivateFile reads a private file under /run/taimux inside the owned container.
func (t *containerTransport) ReadPrivateFile(ctx context.Context, relPath string) ([]byte, error) {
	adapter, err := t.adapter()
	if err != nil {
		return nil, err
	}
	rt := t.client.record.Runtime
	guestPath := path.Join(sandbox.ContainerRuntimeDir, strings.TrimLeft(relPath, "/"))
	if !strings.HasPrefix(guestPath, sandbox.ContainerRuntimeDir+"/") {
		return nil, fmt.Errorf("invalid container private file path %q", relPath)
	}
	stdout, stderr, err := adapter.Run(ctx, "exec", rt.ContainerID, "/bin/cat", guestPath)
	if err != nil {
		return nil, fmt.Errorf("read container private file %s: %w (%s)", guestPath, err, strings.TrimSpace(stderr))
	}
	return []byte(stdout), nil
}

// RemovePrivatePath removes a private file or directory under /run/taimux inside the owned container.
func (t *containerTransport) RemovePrivatePath(ctx context.Context, relPath string) error {
	adapter, err := t.adapter()
	if err != nil {
		return err
	}
	rt := t.client.record.Runtime
	guestPath := path.Join(sandbox.ContainerRuntimeDir, strings.TrimLeft(relPath, "/"))
	if !strings.HasPrefix(guestPath, sandbox.ContainerRuntimeDir+"/") {
		return fmt.Errorf("invalid container private path %q", relPath)
	}
	_, _, err = adapter.Run(ctx, "exec", rt.ContainerID, "/bin/rm", "-rf", guestPath)
	return err
}
