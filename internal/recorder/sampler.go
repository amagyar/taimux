package recorder

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
	"golang.org/x/sys/unix"
)

// ErrSessionEnded signals to RunSampler that the target session has terminated.
var ErrSessionEnded = errors.New("session ended")

type samplerHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

var (
	activeSamplersMu  sync.Mutex
	activeSamplers    = map[string]*samplerHandle{}
	samplerExecutable = os.Executable
)

// SamplerOptions configures the differential viewport sampler loop.
type SamplerOptions struct {
	Client       *tmux.Client
	Recorder     *Recorder
	Session      string
	SessionID    string
	Interval     time.Duration
	Screenshot   config.ScreenshotConfig
	SnapshotFunc func(ctx context.Context) (*tmux.CaptureResult, error)
}

// RunSampler polls the target session viewport at opts.Interval ticks, computes a SHA-256
// digest of (CursorX, CursorY, CursorVisible, ANSI), and writes a PNG frame + `"type": "frame"`
// event only when the viewport changes. It reconciles by immutable SessionID (when present)
// so rapid kill/start name reuse can never cause an old sampler to append to a new incarnation.
func RunSampler(ctx context.Context, opts SamplerOptions) error {
	interval := opts.Interval
	if interval <= 0 && opts.Recorder != nil && opts.Recorder.Meta.IntervalMs > 0 {
		interval = time.Duration(opts.Recorder.Meta.IntervalMs) * time.Millisecond
	}
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	shotCfg := opts.Screenshot
	if shotCfg.FontSize == 0 && opts.Recorder != nil && opts.Recorder.Meta.Screenshot != nil {
		shotCfg = *opts.Recorder.Meta.Screenshot
	}
	sessionID := opts.SessionID
	if sessionID == "" && opts.Recorder != nil {
		sessionID = opts.Recorder.Meta.SessionID
	}

	sessionMatches := func() bool {
		if opts.Client == nil {
			return false
		}
		if sessionID != "" {
			info, err := opts.Client.Session(ctx, opts.Session)
			return err == nil && info != nil && info.ID == sessionID
		}
		return opts.Client.HasSession(ctx, opts.Session)
	}

	sampleOnce := func() (bool, error) {
		if ctx.Err() != nil {
			return false, nil
		}
		if opts.SnapshotFunc != nil {
			snap, err := opts.SnapshotFunc(ctx)
			if errors.Is(err, ErrSessionEnded) {
				return false, nil
			}
			if err != nil {
				if ctx.Err() != nil {
					return false, nil
				}
				return true, nil
			}
			_, _ = opts.Recorder.RecordSnapshot("frame", "screen update", nil, 0, snap, shotCfg)
			if snap != nil && snap.PaneDead {
				recordSessionExitWithCodeIfNeeded(opts.Recorder, shotCfg, snap.ExitCode)
				return false, nil
			}
			return true, nil
		}

		if !sessionMatches() {
			if ctx.Err() != nil {
				return false, nil
			}
			recordSessionExitIfNeeded(opts.Recorder, shotCfg)
			return false, nil
		}
		snap, err := opts.Client.Capture(ctx, tmux.CaptureOptions{
			Session:     opts.Session,
			IncludeANSI: true,
		})
		if err != nil {
			if ctx.Err() != nil {
				return false, nil
			}
			if !sessionMatches() {
				if ctx.Err() != nil {
					return false, nil
				}
				recordSessionExitIfNeeded(opts.Recorder, shotCfg)
				return false, nil
			}
			return true, nil
		}
		// Re-verify session identity after capture before committing so a rapid
		// kill+restart cannot leak a frame from a new incarnation into the old run.
		if sessionID != "" && !sessionMatches() {
			if ctx.Err() != nil {
				return false, nil
			}
			recordSessionExitIfNeeded(opts.Recorder, shotCfg)
			return false, nil
		}
		_, _ = opts.Recorder.RecordSnapshot("frame", "screen update", nil, 0, snap, shotCfg)
		if snap != nil && snap.PaneDead {
			recordSessionExitWithCodeIfNeeded(opts.Recorder, shotCfg, snap.ExitCode)
			return false, nil
		}
		return true, nil
	}

	if keepGoing, err := sampleOnce(); !keepGoing || err != nil {
		return err
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if ctx.Err() != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if ctx.Err() != nil {
				return nil
			}
			if keepGoing, err := sampleOnce(); !keepGoing || err != nil {
				return err
			}
		}
	}
}

func recordSessionExitIfNeeded(rec *Recorder, shotCfg config.ScreenshotConfig) {
	recordSessionExitWithCodeIfNeeded(rec, shotCfg, nil)
}

func recordSessionExitWithCodeIfNeeded(rec *Recorder, shotCfg config.ScreenshotConfig, exitCode *int) {
	if rec == nil {
		return
	}
	_, _ = rec.RecordExitWithCodeIfNeeded(shotCfg, exitCode)
}

func startInProcessSampler(recDir string, opts SamplerOptions) *samplerHandle {
	key := filepath.Clean(recDir)
	ctx, cancel := context.WithCancel(context.Background())
	handle := &samplerHandle{
		cancel: cancel,
		done:   make(chan struct{}),
	}

	activeSamplersMu.Lock()
	prev := activeSamplers[key]
	activeSamplers[key] = handle
	activeSamplersMu.Unlock()
	if prev != nil {
		prev.cancel()
	}

	go func() {
		defer func() {
			close(handle.done)
			activeSamplersMu.Lock()
			if activeSamplers[key] == handle {
				delete(activeSamplers, key)
			}
			activeSamplersMu.Unlock()
		}()
		_ = RunSampler(ctx, opts)
	}()

	return handle
}

// SpawnBackgroundSampler launches a detached `taimux __record-daemon` child process
// (or an in-process goroutine when running inside a `go test` binary) that samples
// the session in the background until the session incarnation terminates.
func SpawnBackgroundSampler(socket, tmuxBin, session, recDir string, intervalMs int, shotCfg config.ScreenshotConfig) error {
	return SpawnBackgroundSamplerForRun(socket, tmuxBin, session, "", recDir, intervalMs, shotCfg)
}

// SpawnBackgroundSamplerForRun launches the background sampler bound to an immutable
// sessionID and recording run directory.
func SpawnBackgroundSamplerForRun(socket, tmuxBin, session, sessionID, recDir string, intervalMs int, shotCfg config.ScreenshotConfig) error {
	_, err := StartBackgroundSamplerForRun(socket, tmuxBin, session, sessionID, recDir, intervalMs, shotCfg)
	return err
}

// StartBackgroundSamplerForRun launches the background sampler bound to an immutable
// sessionID and recording run directory and returns the spawned daemon PID (or 0 for
// in-process test samplers).
func StartBackgroundSamplerForRun(socket, tmuxBin, session, sessionID, recDir string, intervalMs int, shotCfg config.ScreenshotConfig) (int, error) {
	if intervalMs <= 0 {
		intervalMs = 100
	}
	rec, err := OpenSession(recDir)
	if err != nil {
		return 0, err
	}
	if sessionID == "" {
		sessionID = rec.Meta.SessionID
	}

	exe, err := samplerExecutable()
	if err != nil || strings.HasSuffix(exe, ".test") {
		client, err := tmux.NewClient(tmuxBin, socket)
		if err != nil {
			return 0, err
		}
		startInProcessSampler(recDir, SamplerOptions{
			Client:     client,
			Recorder:   rec,
			Session:    session,
			SessionID:  sessionID,
			Interval:   time.Duration(intervalMs) * time.Millisecond,
			Screenshot: shotCfg,
		})
		return 0, nil
	}

	args := []string{
		"__record-daemon",
		"--session", session,
		"--dir", recDir,
		"--interval-ms", strconv.Itoa(intervalMs),
	}
	if sessionID != "" {
		args = append(args, "--session-id", sessionID)
	}
	if socket != "" {
		args = append(args, "--socket", socket)
	}
	if tmuxBin != "" {
		args = append(args, "--tmux-bin", tmuxBin)
	}

	cmd := exec.Command(exe, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	go func() {
		_ = cmd.Wait()
	}()
	return pid, nil
}

// StopSampler stops and joins any in-process sampler registered for runDir and,
// when pid > 0, signals and awaits termination of the detached `__record-daemon`
// process so no late writes occur after shutdown returns.
func StopSampler(ctx context.Context, runDir string, pid int) error {
	if ctx == nil {
		ctx = context.Background()
	}

	if runDir != "" {
		key := filepath.Clean(runDir)
		activeSamplersMu.Lock()
		handle := activeSamplers[key]
		activeSamplersMu.Unlock()
		if handle != nil {
			handle.cancel()
			select {
			case <-handle.done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}

	if pid <= 0 || pid == os.Getpid() {
		return nil
	}
	if err := syscall.Kill(pid, 0); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	if !isRecordDaemonProcess(pid) {
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}

	waitCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		waitCtx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}

	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return nil
		}
		select {
		case <-waitCtx.Done():
			return waitCtx.Err()
		case <-ticker.C:
		}
	}
}

func isRecordDaemonProcess(pid int) bool {
	if sid, err := unix.Getsid(pid); err == nil && sid != pid {
		return false
	}
	if data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline")); err == nil && len(data) > 0 {
		return bytes.Contains(data, []byte("__record-daemon"))
	}
	return true
}
