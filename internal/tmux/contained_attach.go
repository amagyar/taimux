package tmux

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type watchInputState int

const (
	watchStateNormal watchInputState = iota
	watchStatePrefix                 // received Ctrl+B (0x02)
	watchStateEscape                 // received Escape (0x1b)
)

type watchInputAction int

const (
	watchActionNone watchInputAction = iota
	watchActionDetach
	watchActionEmergencyKill
)

// watchInputFilter runs on the host in front of the contained read-only watch PTY.
// Ordinary typing is dropped; Ctrl+B followed by d detaches only this viewer;
// Ctrl+K (directly, after Ctrl+B, or after Escape) triggers host-owned emergency kill.
type watchInputFilter struct {
	state watchInputState
}

func (f *watchInputFilter) ProcessByte(b byte) watchInputAction {
	switch f.state {
	case watchStateNormal:
		switch b {
		case 0x0b: // Ctrl+K
			return watchActionEmergencyKill
		case 0x02: // Ctrl+B
			f.state = watchStatePrefix
			return watchActionNone
		case 0x1b: // Escape
			f.state = watchStateEscape
			return watchActionNone
		default:
			return watchActionNone
		}
	case watchStatePrefix:
		f.state = watchStateNormal
		switch b {
		case 0x0b: // Ctrl+B then Ctrl+K
			return watchActionEmergencyKill
		case 'd', 'D': // Ctrl+B then d -> ordinary detach
			return watchActionDetach
		case 0x02: // Ctrl+B then Ctrl+B -> stay in prefix
			f.state = watchStatePrefix
			return watchActionNone
		case 0x1b:
			f.state = watchStateEscape
			return watchActionNone
		default:
			return watchActionNone
		}
	case watchStateEscape:
		f.state = watchStateNormal
		switch b {
		case 0x0b: // Escape then Ctrl+K
			return watchActionEmergencyKill
		case 0x02:
			f.state = watchStatePrefix
			return watchActionNone
		case 0x1b:
			f.state = watchStateEscape
			return watchActionNone
		default:
			return watchActionNone
		}
	default:
		f.state = watchStateNormal
		return watchActionNone
	}
}

func (c *Client) configureContainedWatchHUD(ctx context.Context, name string) error {
	hudLeft := "#{?client_readonly,#[bg=colour196]#[fg=colour255]#[bold] TAIMUX WATCH #[default] #[fg=colour51]#{session_name}#[default] ,#[bg=colour28]#[fg=colour255]#[bold] TAIMUX INTERACTIVE #[default] #[fg=colour51]#{session_name}#[default] }"
	hudRight := "#{?client_readonly, #[fg=colour226][C-b d] Detach#[default] | #[fg=colour196]#[bold][C-k] EMERGENCY KILL , #[fg=colour226][C-b d] Detach#[default] }"
	cmds := [][]string{
		{"set-option", "-t", name, "status", "on"},
		{"set-option", "-t", name, "status-style", "bg=colour235,fg=colour255"},
		{"set-option", "-t", name, "status-left-length", "80"},
		{"set-option", "-t", name, "status-right-length", "80"},
		{"set-option", "-t", name, "status-left", hudLeft},
		{"set-option", "-t", name, "status-right", hudRight},
	}
	for _, args := range cmds {
		if _, stderr, err := c.runDirect(ctx, false, args...); err != nil {
			return fmt.Errorf("configure contained watch HUD (%s): %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr))
		}
	}
	return nil
}

func (c *Client) attachContained(ctx context.Context, opts AttachOptions) error {
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		return fmt.Errorf("session name cannot be empty")
	}
	if c.record == nil || !c.record.isContained() || c.record.Runtime == nil {
		return fmt.Errorf("session %q is not a contained session", name)
	}
	// Capture immutable ownership BEFORE attaching so a later name reuse or
	// contained server manipulation can never redirect host emergency teardown.
	capturedRec := *c.record
	capturedRT := *c.record.Runtime
	capturedRec.Runtime = &capturedRT

	if err := c.verifyContainerOwnership(ctx, capturedRec); err != nil {
		return err
	}
	if !c.HasSession(ctx, name) {
		return fmt.Errorf("session %q does not exist", name)
	}

	if opts.Watch {
		if err := c.configureContainedWatchHUD(ctx, name); err != nil {
			return err
		}
	}

	stdin := opts.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	ct := &containerTransport{client: c}
	adapter, err := ct.adapter()
	if err != nil {
		return err
	}
	bin := adapter.Binary
	if bin == "" {
		found, lookErr := exec.LookPath(adapter.Engine)
		if lookErr != nil {
			return fmt.Errorf("resolve container engine %q: %w", adapter.Engine, lookErr)
		}
		bin = found
	}

	target := c.sessionTarget(name)
	tmuxArgs := ct.containerTmuxArgs(false, "attach-session", "-t", target)
	if opts.Watch {
		tmuxArgs = append(tmuxArgs, "-r", "-f", "read-only,ignore-size")
	} else {
		tmuxArgs = append(tmuxArgs, "-f", "ignore-size")
	}
	execArgs := append([]string{"exec", "-it", capturedRT.ContainerID}, tmuxArgs...)

	ptm, pts, err := openPTY()
	if err != nil {
		return fmt.Errorf("allocate host PTY for contained attach: %w", err)
	}
	defer ptm.Close()

	// Put host terminal into raw mode if stdin is a TTY, and always restore on return.
	var oldTermios *unix.Termios
	stdinFD, hasStdinFD := fileFD(stdin)
	if hasStdinFD {
		if st, rawErr := makeRaw(stdinFD); rawErr == nil {
			oldTermios = st
			defer func() { _ = restoreTermios(stdinFD, oldTermios) }()
			syncWinsize(stdinFD, int(ptm.Fd()))
		} else {
			setDefaultWinsize(int(ptm.Fd()), 120, 36)
		}
	} else {
		setDefaultWinsize(int(ptm.Fd()), 120, 36)
	}

	cmd := exec.Command(bin, execArgs...)
	cmd.Stdin = pts
	cmd.Stdout = pts
	cmd.Stderr = pts
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
	}
	if err := cmd.Start(); err != nil {
		_ = pts.Close()
		return fmt.Errorf("start contained PTY attach: %w", err)
	}
	_ = pts.Close()

	// Forward terminal resizes (SIGWINCH) from host TTY to the container attach PTY.
	var sigCh chan os.Signal
	stopWinch := make(chan struct{})
	if hasStdinFD && oldTermios != nil {
		sigCh = make(chan os.Signal, 2)
		signal.Notify(sigCh, unix.SIGWINCH)
		go func() {
			for {
				select {
				case <-stopWinch:
					return
				case <-sigCh:
					syncWinsize(stdinFD, int(ptm.Fd()))
				}
			}
		}()
	}
	defer func() {
		close(stopWinch)
		if sigCh != nil {
			signal.Stop(sigCh)
		}
	}()

	cmdDone := make(chan error, 1)
	go func() {
		cmdDone <- cmd.Wait()
	}()

	// Copy PTY output (data only — never interpreted as host commands) to stdout.
	var outWg sync.WaitGroup
	outWg.Add(1)
	go func() {
		defer outWg.Done()
		_, _ = io.Copy(stdout, ptm)
	}()

	emergencyTriggered := make(chan struct{}, 1)
	detachTriggered := make(chan struct{}, 1)
	stopStdin := make(chan struct{})

	go func() {
		buf := make([]byte, 256)
		var filter watchInputFilter
		for {
			n, rErr := stdin.Read(buf)
			if n > 0 {
				if opts.Watch {
					for i := 0; i < n; i++ {
						switch filter.ProcessByte(buf[i]) {
						case watchActionEmergencyKill:
							select {
							case emergencyTriggered <- struct{}{}:
							default:
							}
							return
						case watchActionDetach:
							select {
							case detachTriggered <- struct{}{}:
							default:
							}
							return
						}
					}
				} else {
					if _, wErr := ptm.Write(buf[:n]); wErr != nil {
						return
					}
				}
			}
			if rErr != nil {
				return
			}
			select {
			case <-stopStdin:
				return
			default:
			}
		}
	}()

	stopViewer := func() {
		close(stopStdin)
		_ = ptm.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-cmdDone:
		case <-time.After(2 * time.Second):
		}
		outWg.Wait()
	}

	select {
	case <-emergencyTriggered:
		stopViewer()
		if oldTermios != nil {
			_ = restoreTermios(stdinFD, oldTermios)
			oldTermios = nil
		}
		killCtx, killCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer killCancel()
		if killErr := c.terminateContained(killCtx, capturedRec); killErr != nil {
			_, _ = fmt.Fprintf(stderr, "Emergency termination failed for session %q (container %s): %v\n", capturedRec.Name, capturedRT.ContainerID, killErr)
			return fmt.Errorf("emergency termination failed for session %q (container %s): %w", capturedRec.Name, capturedRT.ContainerID, killErr)
		}
		_, _ = fmt.Fprintf(stderr, "Session %q was terminated.\n", capturedRec.Name)
		return nil

	case <-detachTriggered:
		stopViewer()
		return nil

	case <-ctx.Done():
		stopViewer()
		return ctx.Err()

	case waitErr := <-cmdDone:
		close(stopStdin)
		_ = ptm.Close()
		outWg.Wait()
		if opts.Watch {
			bgCtx, bgCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer bgCancel()
			if !c.HasSession(bgCtx, name) {
				_, _ = fmt.Fprintf(stderr, "Session %q was terminated.\n", name)
				return nil
			}
		}
		return waitErr
	}
}
