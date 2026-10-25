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
	Interval     time.Duration
	Screenshot   config.ScreenshotConfig
	SnapshotFunc func(ctx context.Context) (*tmux.CaptureResult, error)
}

// RunSampler polls the target session viewport at opts.Interval ticks, computes a SHA-256
// digest of (CursorX, CursorY, CursorVisible, ANSI), and writes a PNG frame + `"type": "frame"`
// event only when the viewport changes. It exits cleanly when the session ends or ctx is cancelled.
func RunSampler(ctx context.Context, opts SamplerOptions) error {
	interval := opts.Interval
	if interval <= 0 {
		interval = 100 * time.Millisecond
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
			_, _ = opts.Recorder.RecordSnapshot("frame", "screen update", nil, 0, snap, opts.Screenshot)
			return true, nil
		}

		if opts.Client == nil || !opts.Client.HasSession(ctx, opts.Session) {
			recordSessionExitIfNeeded(opts.Recorder, opts.Screenshot)
			return false, nil
		}
		snap, err := opts.Client.Capture(ctx, tmux.CaptureOptions{
			Session:     opts.Session,
			IncludeANSI: true,
		})
		if err != nil {
			if !opts.Client.HasSession(ctx, opts.Session) {
				recordSessionExitIfNeeded(opts.Recorder, opts.Screenshot)
				return false, nil
			}
			return true, nil
		}
		_, _ = opts.Recorder.RecordSnapshot("frame", "screen update", nil, 0, snap, opts.Screenshot)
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
	events, err := rec.ReadEvents()
	if err == nil && len(events) > 0 {
		lastType := events[len(events)-1].Type
		if lastType == "kill" || lastType == "session_exit" {
			return
		}
	}
	_, _ = rec.RecordSnapshot("session_exit", "session ended", nil, 0, nil, shotCfg)
}

// SpawnBackgroundSampler launches a detached `taimux __record-daemon` child process
// (or an in-process goroutine when running inside a `go test` binary) that samples
// the session in the background until the session terminates.
func SpawnBackgroundSampler(socket, tmuxBin, session, recDir string, intervalMs int, shotCfg config.ScreenshotConfig) error {
	if intervalMs <= 0 {
		intervalMs = 100
	}
	exe, err := os.Executable()
	if err != nil || strings.HasSuffix(exe, ".test") {
		client, err := tmux.NewClient(tmuxBin, socket)
		if err != nil {
			return err
		}
		rec, err := OpenSession(recDir)
		if err != nil {
			return err
		}
		go func() {
			_ = RunSampler(context.Background(), SamplerOptions{
				Client:     client,
				Recorder:   rec,
				Session:    session,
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
