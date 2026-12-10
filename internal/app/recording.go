package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
)

type recordingBinding struct {
	RunID      string                  `json:"run_id"`
	RunDir     string                  `json:"run_dir"`
	SessionID  string                  `json:"session_id"`
	Namespace  string                  `json:"namespace"`
	IntervalMs int                     `json:"interval_ms"`
	SamplerPID int                     `json:"sampler_pid,omitempty"`
	Screenshot config.ScreenshotConfig `json:"screenshot"`
}

func saveRecordingBinding(dir string, b recordingBinding) error {
	return atomicJSON(dir, "recording.json", b)
}

func removeRecordingBinding(dir string) {
	_ = os.Remove(filepath.Join(dir, "recording.json"))
}

func loadRecordingBinding(dir string) (*recordingBinding, error) {
	data, err := os.ReadFile(filepath.Join(dir, "recording.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var b recordingBinding
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("parse recording binding: %w", err)
	}
	if b.RunDir == "" || b.RunID == "" {
		return nil, fmt.Errorf("invalid recording binding")
	}
	return &b, nil
}

// ActiveRecordingDir returns the immutable recording run directory bound to an active
// session ID in namespace, or "" if that session incarnation was not started with recording.
func ActiveRecordingDir(namespace, sessionID string) (string, error) {
	dir, err := existingRuntimeDir(namespace, sessionID)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	b, err := loadRecordingBinding(dir)
	if err != nil || b == nil {
		return "", err
	}
	return b.RunDir, nil
}

// sessionEndedFallback upgrades a missing/unavailable session error to session_ended
// when a recording for that session in the same namespace ended with session_exit.
func (s *Service) sessionEndedFallback(session string, origErr error) error {
	appErr := applicationError(origErr)
	var typed *Error
	if !errors.As(appErr, &typed) || (typed.Code != "session_not_found" && typed.Code != "session_unavailable") {
		return appErr
	}
	recRoot := recorder.ResolveOutputDir(s.Recording.OutputDir, "")
	rec, err := recorder.FindSessionInNamespace(recRoot, s.Client.Socket, session)
	if (err != nil || rec == nil) && s.Recording.OutputDir == "" {
		rec, err = recorder.LookupUserRunBySession(s.Client.Socket, session)
	}
	if err != nil || rec == nil {
		return appErr
	}
	events, err := rec.ReadEvents()
	if err != nil || len(events) == 0 {
		return appErr
	}
	last := events[len(events)-1]
	if last.Type != "session_exit" {
		return appErr
	}
	msg := fmt.Sprintf("session %q ended", session)
	if last.ExitCode != nil {
		msg = fmt.Sprintf("session %q ended (exit %d)", session, *last.ExitCode)
	}
	return &Error{Code: "session_ended", Message: msg, Cause: origErr}
}

func (s *Service) initSessionRecording(ctx context.Context, dir string, info *tmux.SessionInfo, workDir string) error {
	if !s.Recording.Enabled {
		return nil
	}
	recRoot := recorder.ResolveOutputDir(s.Recording.OutputDir, workDir)
	intervalMs := s.Recording.IntervalMs
	if intervalMs <= 0 {
		intervalMs = 100
	}
	shotCfg := s.Screenshot
	rec, err := recorder.InitRun(recRoot, recorder.InitOptions{
		Namespace:  s.Client.Socket,
		SessionID:  info.ID,
		Session:    info.Name,
		Cols:       info.Cols,
		Rows:       info.Rows,
		IntervalMs: intervalMs,
		Screenshot: &shotCfg,
	})
	if err != nil {
		return fmt.Errorf("initialize recording: %w", err)
	}

	var samplerPID int
	rollback := func(cause error) error {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		_ = recorder.StopSampler(stopCtx, rec.Dir, samplerPID)
		cancel()
		removeRecordingBinding(dir)
		_ = recorder.CleanupPartialRun(recRoot, rec.Meta.RunID)
		return cause
	}

	binding := recordingBinding{
		RunID:      rec.Meta.RunID,
		RunDir:     rec.Dir,
		SessionID:  info.ID,
		Namespace:  s.Client.Socket,
		IntervalMs: intervalMs,
		Screenshot: shotCfg,
	}
	if err := saveRecordingBinding(dir, binding); err != nil {
		return rollback(fmt.Errorf("persist recording binding: %w", err))
	}

	snap, _ := s.Client.Capture(ctx, tmux.CaptureOptions{
		Session:     info.Name,
		IncludeANSI: true,
	})
	if _, err := rec.RecordEvent(recorder.EventOptions{
		Type:       "start",
		Summary:    fmt.Sprintf("start %s (%dx%d)", info.Name, info.Cols, info.Rows),
		Snapshot:   snap,
		Screenshot: shotCfg,
	}); err != nil {
		return rollback(fmt.Errorf("record start event: %w", err))
	}

	spawnFn := s.spawnSampler
	if spawnFn == nil {
		spawnFn = recorder.StartBackgroundSamplerForRun
	}
	pid, err := spawnFn(
		s.Client.Socket,
		s.Client.Binary,
		info.Name,
		info.ID,
		rec.Dir,
		intervalMs,
		shotCfg,
	)
	samplerPID = pid
	if err != nil {
		return rollback(fmt.Errorf("start recording sampler: %w", err))
	}
	if pid > 0 {
		binding.SamplerPID = pid
		if err := saveRecordingBinding(dir, binding); err != nil {
			return rollback(fmt.Errorf("persist recording sampler pid: %w", err))
		}
	}

	info.RecordingRunID = rec.Meta.RunID
	info.RecordingDir = rec.Dir
	_ = recorder.RecordUserRunIndex(recorder.UserIndexEntry{
		Namespace:     s.Client.Socket,
		Session:       info.Name,
		RunID:         rec.Meta.RunID,
		RunDir:        rec.Dir,
		CreatedUnixMs: rec.Meta.StartUnixMs,
	})
	return nil
}

func stopSessionSampler(ctx context.Context, namespace, sessionID string) {
	if sessionID == "" {
		return
	}
	dir, err := existingRuntimeDir(namespace, sessionID)
	if err != nil {
		return
	}
	b, err := loadRecordingBinding(dir)
	if err != nil || b == nil {
		return
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = recorder.StopSampler(stopCtx, b.RunDir, b.SamplerPID)
}

func recordToBinding(dir, expectedSessionID string, opts recorder.EventOptions) error {
	b, err := loadRecordingBinding(dir)
	if err != nil {
		return err
	}
	if b == nil {
		return nil
	}
	if expectedSessionID != "" && b.SessionID != "" && b.SessionID != expectedSessionID {
		return fmt.Errorf("recording binding session mismatch")
	}
	rec, err := recorder.OpenSession(b.RunDir)
	if err != nil {
		return err
	}
	if rec.Meta.RunID != b.RunID {
		return fmt.Errorf("recording run identity mismatch")
	}
	if opts.Screenshot.FontSize == 0 {
		opts.Screenshot = b.Screenshot
	}
	_, err = rec.RecordEvent(opts)
	return err
}

func recordJobCompletionOnce(dir string, job *jobRecord, snap *tmux.CaptureResult) error {
	if job == nil {
		return nil
	}
	b, err := loadRecordingBinding(dir)
	if err != nil || b == nil {
		return err
	}
	markerPath, err := jobPath(dir, job.ID, ".recorded")
	if err != nil {
		return err
	}
	// Atomically claim once-only completion recording for this job ID.
	f, err := os.OpenFile(markerPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return nil
		}
		return err
	}
	_ = f.Close()

	var durationMs int64
	if job.FinishedAt != nil && !job.StartedAt.IsZero() {
		durationMs = job.FinishedAt.Sub(job.StartedAt).Milliseconds()
		if durationMs < 0 {
			durationMs = 0
		}
	}
	recErr := recordToBinding(dir, job.SessionID, recorder.EventOptions{
		Type:       "job_" + job.State,
		Summary:    job.Command,
		JobID:      job.ID,
		ExitCode:   job.ExitCode,
		DurationMs: durationMs,
		Snapshot:   snap,
	})
	if recErr != nil {
		_ = os.WriteFile(markerPath, []byte(recErr.Error()), 0o600)
	}
	return recErr
}

func readJobRecordingError(dir, jobID string) string {
	markerPath, err := jobPath(dir, jobID, ".recorded")
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(markerPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func formatSendSummary(opts tmux.SendOptions) string {
	var base string
	if opts.Text != nil {
		base = fmt.Sprintf("text %q", *opts.Text)
	} else if len(opts.Keys) > 0 {
		base = strings.Join(opts.Keys, " ")
	} else {
		base = "send"
	}
	var extras []string
	if opts.Enter {
		extras = append(extras, "enter")
	}
	if opts.EnterDelay > 0 {
		extras = append(extras, fmt.Sprintf("enter-delay=%s", opts.EnterDelay))
	}
	if opts.Settle > 0 {
		extras = append(extras, fmt.Sprintf("settle=%s", opts.Settle))
	}
	if opts.WaitFor != "" {
		extras = append(extras, fmt.Sprintf("wait-for=%q", opts.WaitFor))
	}
	if opts.WaitForNew != "" {
		extras = append(extras, fmt.Sprintf("wait-for-new=%q", opts.WaitForNew))
	}
	if opts.WaitForGone != "" {
		extras = append(extras, fmt.Sprintf("wait-for-gone=%q", opts.WaitForGone))
	}
	if len(extras) > 0 {
		return base + " (" + strings.Join(extras, ", ") + ")"
	}
	return base
}

func formatMouseEvent(opts tmux.MouseOptions) (string, string) {
	if opts.Action == tmux.MouseActionScroll {
		lines := opts.ScrollLines
		if lines <= 0 {
			lines = 3
		}
		return "scroll", fmt.Sprintf("scroll %s (%d,%d) x%d", opts.ScrollDirection, opts.Col, opts.Row, lines)
	}
	action := string(opts.Action)
	if action == "" {
		action = "mouse"
	}
	if opts.Match != "" {
		return action, fmt.Sprintf("%s match=%q", action, opts.Match)
	}
	return action, fmt.Sprintf("%s (%d,%d)", action, opts.Col, opts.Row)
}

func formatWaitSummary(opts tmux.WaitOptions) string {
	var parts []string
	if opts.For > 0 {
		parts = append(parts, fmt.Sprintf("for=%s", opts.For))
	}
	if opts.WaitFor != "" {
		parts = append(parts, fmt.Sprintf("wait-for=%q", opts.WaitFor))
	}
	if opts.WaitForNew != "" {
		parts = append(parts, fmt.Sprintf("wait-for-new=%q", opts.WaitForNew))
	}
	if opts.WaitForGone != "" {
		parts = append(parts, fmt.Sprintf("wait-for-gone=%q", opts.WaitForGone))
	}
	if opts.Settle > 0 {
		parts = append(parts, fmt.Sprintf("settle=%s", opts.Settle))
	}
	if len(parts) == 0 {
		return "wait"
	}
	return strings.Join(parts, " ")
}

func formatCaptureSummary(opts tmux.CaptureOptions) string {
	if opts.Scrollback > 0 {
		return fmt.Sprintf("capture scrollback=%d", opts.Scrollback)
	}
	return "capture"
}

func recordErrorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
