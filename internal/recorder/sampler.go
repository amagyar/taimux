package recorder

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/tmux"
)

// ErrSessionEnded signals to RunSampler that the target session has terminated.
var ErrSessionEnded = errors.New("session ended")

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
		if opts.SnapshotFunc != nil {
			snap, err := opts.SnapshotFunc(ctx)
			if errors.Is(err, ErrSessionEnded) {
				return false, nil
			}
			if err != nil {
				return true, nil
			}
			_, _ = opts.Recorder.RecordSnapshot("frame", "screen update", nil, 0, snap, shotCfg)
			return true, nil
		}

		if !sessionMatches() {
			recordSessionExitIfNeeded(opts.Recorder, shotCfg)
			return false, nil
		}
		snap, err := opts.Client.Capture(ctx, tmux.CaptureOptions{
			Session:     opts.Session,
			IncludeANSI: true,
		})
		if err != nil {
			if !sessionMatches() {
				recordSessionExitIfNeeded(opts.Recorder, shotCfg)
				return false, nil
			}
			return true, nil
		}
		// Re-verify session identity after capture before committing so a rapid
		// kill+restart cannot leak a frame from a new incarnation into the old run.
		if sessionID != "" && !sessionMatches() {
			recordSessionExitIfNeeded(opts.Recorder, shotCfg)
			return false, nil
		}
		_, _ = opts.Recorder.RecordSnapshot("frame", "screen update", nil, 0, snap, shotCfg)
		return true, nil
	}

	if keepGoing, err := sampleOnce(); !keepGoing || err != nil {
		return err
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if keepGoing, err := sampleOnce(); !keepGoing || err != nil {
				return err
			}
		}
	}
}

func recordSessionExitIfNeeded(rec *Recorder, shotCfg config.ScreenshotConfig) {
	if rec == nil {
		return
	}
	_, _ = rec.RecordExitIfNeeded(shotCfg)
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
	if intervalMs <= 0 {
		intervalMs = 100
	}
	rec, err := OpenSession(recDir)
	if err != nil {
		return err
	}
	if sessionID == "" {
		sessionID = rec.Meta.SessionID
	}

	exe, err := os.Executable()
	if err != nil || strings.HasSuffix(exe, ".test") {
		client, err := tmux.NewClient(tmuxBin, socket)
		if err != nil {
			return err
		}
		go func() {
			_ = RunSampler(context.Background(), SamplerOptions{
				Client:     client,
				Recorder:   rec,
				Session:    session,
				SessionID:  sessionID,
				Interval:   time.Duration(intervalMs) * time.Millisecond,
				Screenshot: shotCfg,
			})
		}()
		return nil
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
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
