package tmux

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
)

// ExecContained executes a stateful shell command inside a full-containment session
// using only in-container private storage (/run/taimux/exec-<nonce>/) over the
// container transport, without mounting host runtime/registry directories.
func (c *Client) ExecContained(ctx context.Context, opts ExecOptions) (*ExecResult, error) {
	session := strings.TrimSpace(opts.Session)
	if session == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if strings.TrimSpace(opts.Command) == "" {
		return nil, fmt.Errorf("command cannot be empty")
	}
	b, err := c.Bind(ctx, session)
	if err != nil {
		return nil, err
	}
	if b.record == nil || !b.record.isContained() || b.record.Runtime == nil {
		return nil, fmt.Errorf("session %q is not a full-containment session", session)
	}
	ct := &containerTransport{client: b}

	nonce := randomSessionID()[:12]
	execRelDir := "exec-" + nonce
	waitChan := "taimux-exec-" + nonce
	guestExecDir := path.Join(sandbox.ContainerRuntimeDir, execRelDir)

	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ct.RemovePrivatePath(cleanCtx, execRelDir)
	}()

	cmdRel := path.Join(execRelDir, "cmd.sh")
	runRel := path.Join(execRelDir, "run.sh")
	outRel := path.Join(execRelDir, "out.txt")
	exitRel := path.Join(execRelDir, "exit.txt")

	cmdScript := opts.Command
	if !strings.HasSuffix(cmdScript, "\n") {
		cmdScript += "\n"
	}
	if _, err := ct.WritePrivateFile(ctx, cmdRel, []byte(cmdScript)); err != nil {
		return nil, err
	}

	wrapper := fmt.Sprintf(`__tmx_exec_dir=%s
{ . "$__tmx_exec_dir/cmd.sh"; } >"$__tmx_exec_dir/out.txt" 2>&1
__tmx_ec=$?
printf '%%d\n' "$__tmx_ec" >"$__tmx_exec_dir/exit.txt.tmp"
mv -f "$__tmx_exec_dir/exit.txt.tmp" "$__tmx_exec_dir/exit.txt"
tmux -S %s wait-for -U %s >/dev/null 2>&1 || true
unset __tmx_exec_dir __tmx_ec
`, shellQuote(guestExecDir), shellQuote(b.record.Runtime.SocketPath), shellQuote(waitChan))

	runPath, err := ct.WritePrivateFile(ctx, runRel, []byte(wrapper))
	if err != nil {
		return nil, err
	}

	// Acquire the wait-for lock before triggering the command so fast commands
	// cannot unlock before the host subscribes.
	if _, lockStderr, lockErr := b.runDirect(ctx, false, "wait-for", "-L", waitChan); lockErr != nil {
		return nil, fmt.Errorf("lock contained exec completion channel: %w (%s)", lockErr, strings.TrimSpace(lockStderr))
	}

	// Leading space respects HISTCONTROL=ignorespace.
	if stderr, err := b.sendKeys(ctx, session, "-l", " . "+shellQuote(runPath)); err != nil {
		_, _, _ = b.runDirect(context.Background(), false, "wait-for", "-U", waitChan)
		return nil, fmt.Errorf("send contained exec command: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if stderr, err := b.sendKeys(ctx, session, "Enter"); err != nil {
		_, _, _ = b.runDirect(context.Background(), false, "wait-for", "-U", waitChan)
		return nil, fmt.Errorf("send contained exec Enter: %w (%s)", err, strings.TrimSpace(stderr))
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	_, waitStderr, waitErr := b.runDirect(waitCtx, false, "wait-for", "-L", waitChan)
	if waitErr == nil {
		_, _, _ = b.runDirect(context.Background(), false, "wait-for", "-U", waitChan)
	}
	result := &ExecResult{
		Session:  session,
		Command:  opts.Command,
		ExitCode: -1,
		State:    "completed",
	}

	if waitErr != nil {
		if errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
			result.TimedOut = true
			result.State = "timed_out"
			if opts.KillOnTimeout {
				killCtx, killCancel := context.WithTimeout(context.Background(), 3*time.Second)
				_, _ = b.sendKeys(killCtx, session, "C-c")
				time.Sleep(150 * time.Millisecond)
				killCancel()
			}
			readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
			if outBytes, rErr := ct.ReadPrivateFile(readCtx, outRel); rErr == nil {
				result.Output = strings.TrimRight(string(outBytes), "\n")
			}
			readCancel()
			return result, fmt.Errorf("%w after %s", ErrExecTimeout, timeout)
		}
		return result, fmt.Errorf("wait for contained exec completion: %w (%s)", waitErr, strings.TrimSpace(waitStderr))
	}

	if outBytes, rErr := ct.ReadPrivateFile(ctx, outRel); rErr == nil {
		result.Output = strings.TrimRight(string(outBytes), "\n")
	}
	exitBytes, err := ct.ReadPrivateFile(ctx, exitRel)
	if err != nil {
		return result, fmt.Errorf("read contained exec exit status: %w", err)
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(exitBytes)))
	if err != nil {
		return result, fmt.Errorf("parse contained exec exit status %q: %w", strings.TrimSpace(string(exitBytes)), err)
	}
	result.ExitCode = code
	return result, nil
}
