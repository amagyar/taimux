// Package app owns the transport-neutral session and job operations shared by
// the CLI and MCP adapters. Execution always uses the registered tmux pane.
package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
)

// Error is a stable application error shared by both transports.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	JobID   string `json:"job_id,omitempty"`
	State   string `json:"state,omitempty"`
	Cause   error  `json:"-"`
}

func (e *Error) Unwrap() error { return e.Cause }

func (e *Error) Error() string {
	message := e.Code + ": " + e.Message
	if e.JobID != "" {
		message += " (job_id=" + e.JobID + ")"
	}
	return message
}

// Shared viewport dimension bounds enforced by both Start and Resize.
const (
	MinViewportCols = 1
	MaxViewportCols = 1000
	MinViewportRows = 1
	MaxViewportRows = 500
)

func applicationError(err error) error {
	if err == nil {
		return nil
	}
	var existing *Error
	if errors.As(err, &existing) {
		return existing
	}
	var ended *tmux.SessionEndedError
	if errors.As(err, &ended) {
		return &Error{Code: "session_ended", Message: ended.Error(), Cause: err}
	}
	if errors.Is(err, tmux.ErrSessionEnded) {
		return &Error{Code: "session_ended", Message: err.Error(), Cause: err}
	}
	if errors.Is(err, tmux.ErrWaitTimeout) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: "wait_timeout", Message: err.Error(), Cause: err}
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Code: "observation_cancelled", Message: err.Error(), Cause: err}
	}
	if errors.Is(err, tmux.ErrExecTimeout) {
		return &Error{Code: "exec_timeout", Message: err.Error(), Cause: err}
	}
	code := "session_unavailable"
	if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "no session named") {
		code = "session_not_found"
	} else if strings.Contains(err.Error(), "already exists") {
		code = "session_already_exists"
	} else if strings.Contains(err.Error(), "not found in visible viewport") {
		code = "match_not_found"
	} else if strings.Contains(err.Error(), "cannot be empty") ||
		strings.Contains(err.Error(), "invalid session name") ||
		strings.Contains(err.Error(), "cannot contain") ||
		strings.Contains(err.Error(), "unsupported mouse") ||
		strings.Contains(err.Error(), "outside the") ||
		strings.Contains(err.Error(), "invalid match regex") {
		code = "invalid_argument"
	}
	return &Error{Code: code, Message: err.Error(), Cause: err}
}

type Service struct {
	Client              *tmux.Client
	OutputLimit         int64
	Recording           config.RecordingConfig
	Screenshot          config.ScreenshotConfig
	SnapshotTTL         time.Duration
	SnapshotCacheBudget int64
	spawnSampler        func(socket, tmuxBin, session, sessionID, recDir string, intervalMs int, shotCfg config.ScreenshotConfig) (int, error)
}

func New(client *tmux.Client, limits ...int64) *Service {
	s := &Service{
		Client:      client,
		OutputLimit: DefaultOutputLimit,
		Screenshot:  config.Default().Screenshot,
	}
	if len(limits) > 0 {
		s.OutputLimit = limits[0]
	}
	return s
}

// NewWithConfig constructs a Service using resolved runtime, recording, and screenshot config.
func NewWithConfig(client *tmux.Client, cfg config.Config) *Service {
	s := New(client, cfg.Runtime.MaxOutputBytes)
	s.Recording = cfg.Recording
	s.Screenshot = cfg.Screenshot
	return s
}

func (s *Service) Session(ctx context.Context, name string) (*tmux.SessionInfo, error) {
	info, err := s.Client.Session(ctx, name)
	return info, applicationError(err)
}

func (s *Service) Start(ctx context.Context, opts tmux.StartOptions) (*tmux.SessionInfo, error) {
	if opts.Cols < 0 || opts.Rows < 0 || opts.Cols > MaxViewportCols || opts.Rows > MaxViewportRows {
		return nil, invalid("viewport", fmt.Sprintf("dimensions must be within cols %d..%d and rows %d..%d (or 0 for default)", MinViewportCols, MaxViewportCols, MinViewportRows, MaxViewportRows))
	}
	if err := opts.SandboxPolicy.Validate(); err != nil {
		return nil, invalid("sandbox", err.Error())
	}
	info, err := s.Client.Start(ctx, opts)
	if err != nil {
		return info, applicationError(err)
	}
	dir, err := runtimeDir(s.Client.Socket, info.ID)
	if err != nil {
		_ = s.Client.Kill(context.WithoutCancel(ctx), info.Name)
		return nil, err
	}
	if err := publishEvent(dir, info.ID, "start", ""); err != nil {
		_ = s.Client.Kill(context.WithoutCancel(ctx), info.Name)
		return nil, err
	}
	if err := s.initSessionRecording(ctx, dir, info, opts.WorkDir); err != nil {
		// Transactional rollback: clean up newly created session on recording init failure.
		_ = s.Client.Kill(context.WithoutCancel(ctx), info.Name)
		return nil, &Error{Code: "recording_init_failed", Message: err.Error(), Cause: err}
	}
	return info, nil
}
func (s *Service) List(ctx context.Context) ([]tmux.SessionInfo, error) { return s.Client.List(ctx) }

func (s *Service) Resize(ctx context.Context, name string, cols, rows int) (*tmux.SessionInfo, error) {
	if cols < MinViewportCols || cols > MaxViewportCols || rows < MinViewportRows || rows > MaxViewportRows {
		return nil, invalid("viewport", fmt.Sprintf("dimensions must be within cols %d..%d and rows %d..%d (got %dx%d)", MinViewportCols, MaxViewportCols, MinViewportRows, MaxViewportRows, cols, rows))
	}
	bound, err := s.Client.Bind(ctx, name)
	if err != nil {
		return nil, s.sessionEndedFallback(name, err)
	}
	info, err := bound.Session(ctx, name)
	if err != nil {
		return nil, s.sessionEndedFallback(name, err)
	}
	if info.PaneDead {
		return nil, applicationError(&tmux.SessionEndedError{Session: name, ExitCode: info.ExitCode})
	}
	updated, err := bound.Resize(ctx, name, cols, rows)
	if err != nil {
		return nil, applicationError(err)
	}
	if dir, dirErr := runtimeDir(s.Client.Socket, info.ID); dirErr == nil {
		snap, _ := bound.Capture(ctx, tmux.CaptureOptions{Session: name, IncludeANSI: true})
		_ = recordToBinding(dir, info.ID, recorder.EventOptions{
			Type:     "resize",
			Summary:  fmt.Sprintf("resize %s (%dx%d)", name, cols, rows),
			Snapshot: snap,
		})
	}
	return updated, nil
}
func (s *Service) Kill(ctx context.Context, name string) error {
	bound, err := s.Client.Bind(ctx, name)
	if err != nil {
		// Responsive tmux is not required to terminate a registered protected/full
		// session or reconcile an unconfirmed teardown.
		registeredID := s.Client.RegisteredSessionID(name)
		if killErr := s.Client.Kill(ctx, name); killErr == nil {
			if registeredID != "" {
				stopSessionSampler(ctx, s.Client.Socket, registeredID)
			}
			return nil
		} else {
			return applicationError(killErr)
		}
	}
	info, err := bound.Session(ctx, name)
	if err != nil {
		registeredID := s.Client.RegisteredSessionID(name)
		if killErr := bound.Kill(ctx, name); killErr == nil {
			if registeredID != "" {
				stopSessionSampler(ctx, s.Client.Socket, registeredID)
			}
			return nil
		}
		return err
	}
	finalSnap, _ := bound.Capture(ctx, tmux.CaptureOptions{Session: name, IncludeANSI: true})
	s.terminating(info.ID)
	if err = bound.Kill(ctx, name); err != nil {
		return applicationError(err)
	}
	stopSessionSampler(ctx, s.Client.Socket, info.ID)
	dir, err := runtimeDir(s.Client.Socket, info.ID)
	if err != nil {
		return err
	}
	_ = recordToBinding(dir, info.ID, recorder.EventOptions{
		Type:     "kill",
		Summary:  fmt.Sprintf("kill %s", name),
		Snapshot: finalSnap,
	})
	return publishEvent(dir, info.ID, "kill", "")
}

func (s *Service) EmergencyKill(ctx context.Context, name, id string, server ...string) error {
	sessionID := id
	if checkedID, err := s.Client.CheckEmergencyIdentity(ctx, name, id); err == nil {
		sessionID = checkedID
		s.terminating(checkedID)
	}
	err := s.Client.EmergencyKill(ctx, name, id, server...)
	if err == nil && sessionID != "" {
		stopSessionSampler(ctx, s.Client.Socket, sessionID)
	}
	return err
}

// KillByID terminates a session only if its immutable identity matches id.
func (s *Service) KillByID(ctx context.Context, name, id string) error {
	if strings.TrimSpace(id) == "" {
		return invalid("id", "session identity cannot be empty")
	}
	if registered := s.Client.RegisteredSessionID(name); registered != "" && registered != id {
		return &Error{
			Code:    "identity_mismatch",
			Message: fmt.Sprintf("session %q identity changed (expected %s, found %s); refusing to terminate replacement session", name, id, registered),
		}
	}
	s.terminating(id)
	if err := s.Client.KillByID(ctx, name, id); err != nil {
		if strings.Contains(err.Error(), "identity mismatch") {
			return &Error{Code: "identity_mismatch", Message: err.Error(), Cause: err}
		}
		return applicationError(err)
	}
	stopSessionSampler(ctx, s.Client.Socket, id)
	if dir, err := runtimeDir(s.Client.Socket, id); err == nil {
		_ = publishEvent(dir, id, "kill", "")
	}
	return nil
}
func (s *Service) KillAll(ctx context.Context) error {
	sessions, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, info := range sessions {
		if err = s.Kill(ctx, info.Name); err != nil {
			return err
		}
	}
	return s.Client.KillAll(ctx)
}

func (s *Service) checkWatcherGate(info *tmux.SessionInfo) error {
	if info != nil && info.RequireWatcher && info.Watchers == 0 {
		return &Error{
			Code:    "no_watcher",
			Message: fmt.Sprintf("session %q requires an active read-only human watcher; run `taimux attach -w %s` first", info.Name, info.Name),
		}
	}
	return nil
}

func (s *Service) Exec(ctx context.Context, opts tmux.ExecOptions) (*tmux.ExecResult, error) {
	if opts.Timeout < 0 {
		return nil, invalid("timeout", "must be nonnegative")
	}
	if info, err := s.Client.Session(ctx, opts.Session); err == nil {
		if err := s.checkWatcherGate(info); err != nil {
			return nil, err
		}
		if info.ExecutionMode == "full" {
			res, execErr := s.Client.ExecContained(ctx, opts)
			if dir, dirErr := existingRuntimeDir(s.Client.Socket, info.ID); dirErr == nil {
				var exitCode *int
				if res != nil && !res.TimedOut {
					ec := res.ExitCode
					exitCode = &ec
				}
				snap, _ := s.Client.Capture(context.WithoutCancel(ctx), tmux.CaptureOptions{Session: opts.Session, IncludeANSI: true})
				evType := "exec"
				if res != nil && res.TimedOut {
					evType = "exec_timeout"
				}
				if recErr := recordToBinding(dir, info.ID, recorder.EventOptions{
					Type:     evType,
					Summary:  opts.Command,
					ExitCode: exitCode,
					Snapshot: snap,
				}); recErr != nil && res != nil {
					res.RecordingError = recErr.Error()
				}
			}
			return res, applicationError(execErr)
		}
	}
	job, err := s.Submit(ctx, SubmitOptions{Session: opts.Session, Command: opts.Command})
	if err != nil {
		return nil, err
	}
	current, waitErr := s.WaitJob(ctx, job.ID, opts.Timeout)
	if current == nil {
		current = job
	}
	result := &tmux.ExecResult{
		Session:        opts.Session,
		Command:        opts.Command,
		ExitCode:       -1,
		JobID:          job.ID,
		State:          current.State,
		Reason:         current.Reason,
		RecordingError: job.RecordingError,
	}
	if result.RecordingError == "" {
		if dir, dirErr := existingRuntimeDir(s.Client.Socket, job.SessionID); dirErr == nil {
			result.RecordingError = readJobRecordingError(dir, job.ID)
		}
	}
	if current.ExitCode != nil {
		result.ExitCode = *current.ExitCode
	}
	outputCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	page, pageErr := s.Output(outputCtx, job.ID, OutputOptions{})
	if pageErr == nil {
		result.Output = strings.TrimRight(page.Text, "\n")
		result.NextOffset = page.NextOffset
		result.HasMore = page.HasMore
		result.OutputIncomplete = page.OutputIncomplete
	}
	if waitErr != nil {
		result.TimedOut = errors.Is(waitErr, context.DeadlineExceeded)
		if opts.KillOnTimeout && result.TimedOut {
			cancelCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			cancelled, cancelErr := s.Cancel(cancelCtx, job.ID)
			if cancelled != nil && cancelled.State != "" {
				result.State = cancelled.State
				result.Reason = cancelled.Reason
				result.OutputIncomplete = cancelled.OutputIncomplete
				if cancelled.ExitCode != nil {
					result.ExitCode = *cancelled.ExitCode
				}
			}
			if refreshed, err := s.Output(cancelCtx, job.ID, OutputOptions{}); err == nil {
				result.Output = strings.TrimRight(refreshed.Text, "\n")
				result.NextOffset = refreshed.NextOffset
				result.HasMore = refreshed.HasMore
				result.OutputIncomplete = refreshed.OutputIncomplete
			}
			stopCancel()
			if cancelErr != nil {
				var appErr *Error
				if errors.As(cancelErr, &appErr) && result.Reason == "" {
					result.Reason = appErr.Code
				}
				return result, fmt.Errorf("%w after %s (job_id=%s): %w", tmux.ErrExecTimeout, opts.Timeout, job.ID, cancelErr)
			}
		}
		if result.TimedOut {
			return result, fmt.Errorf("%w after %s (job_id=%s)", tmux.ErrExecTimeout, opts.Timeout, job.ID)
		}
		return result, waitErr
	}
	if pageErr != nil {
		return result, pageErr
	}
	if current.State != "completed" {
		msg := current.Reason
		if msg == "" {
			msg = fmt.Sprintf("job ended in state %q", current.State)
		}
		return result, &Error{Code: current.State, Message: msg, JobID: job.ID, State: current.State}
	}
	return result, nil
}
func (s *Service) Send(ctx context.Context, opts tmux.SendOptions) (*tmux.CaptureResult, error) {
	if err := validateObservation(opts.WaitFor, opts.WaitForNew, opts.WaitForGone, opts.Settle, opts.Timeout, opts.Scrollback); err != nil {
		return nil, err
	}
	if err := ValidateMaxBytes(opts.MaxBytes); err != nil {
		return nil, err
	}
	if opts.Text != nil && len(opts.Keys) > 0 {
		return nil, invalid("text", "cannot combine literal text and keys")
	}
	if err := ValidateEnterDelay(opts.EnterDelay); err != nil {
		return nil, err
	}
	bound, err := s.Client.Bind(ctx, opts.Session)
	if err != nil {
		return nil, s.sessionEndedFallback(opts.Session, err)
	}
	info, err := bound.Session(ctx, opts.Session)
	if err != nil {
		return nil, s.sessionEndedFallback(opts.Session, err)
	}
	if info.PaneDead {
		return nil, applicationError(&tmux.SessionEndedError{Session: opts.Session, ExitCode: info.ExitCode})
	}
	if err := s.checkWatcherGate(info); err != nil {
		return nil, err
	}
	var reply mutationReply
	if err = s.rpc(ctx, info, "send", opts, &reply); err != nil {
		return nil, err
	}
	res, err := bound.Capture(ctx, tmux.CaptureOptions{Session: opts.Session, IncludeANSI: true, Settle: opts.Settle, WaitFor: opts.WaitFor, WaitForNew: opts.WaitForNew, WaitForGone: opts.WaitForGone, BaselineText: &reply.Baseline, Timeout: opts.Timeout, Scrollback: opts.Scrollback, Styles: opts.Styles})
	if err != nil && (errors.Is(err, tmux.ErrSessionEnded) || errors.Is(err, tmux.ErrWaitTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		err = applicationError(err)
	}
	if dir, dirErr := runtimeDir(s.Client.Socket, info.ID); dirErr == nil {
		recErr := recordToBinding(dir, info.ID, recorder.EventOptions{
			Type:     "send",
			Summary:  formatSendSummary(opts),
			JobID:    opts.JobID,
			Snapshot: res,
		})
		if res != nil && recErr != nil {
			res.RecordingError = recErr.Error()
		}
	}
	if res != nil {
		res.Protection = info.Protection
		if wc, wcErr := bound.WatcherCount(ctx, opts.Session); wcErr == nil {
			res.Watchers = wc
		}
		if paged, pageErr := s.paginateCaptureResult(ctx, info.ID, res, opts.MaxBytes); pageErr != nil {
			return nil, pageErr
		} else {
			res = paged
		}
	}
	return res, err
}
func (s *Service) Mouse(ctx context.Context, opts tmux.MouseOptions) (*tmux.CaptureResult, error) {
	if err := validateObservation(opts.WaitFor, opts.WaitForNew, opts.WaitForGone, opts.Settle, opts.Timeout, opts.Scrollback); err != nil {
		return nil, err
	}
	if err := ValidateMaxBytes(opts.MaxBytes); err != nil {
		return nil, err
	}
	if opts.Match != "" {
		if opts.MatchIndex < 0 {
			return nil, invalid("match_index", "must be nonnegative")
		}
		if _, _, err := tmux.ResolveMatchCoords("", opts.Match, 0, 0, 0); err != nil && strings.Contains(err.Error(), "invalid match regex") {
			return nil, invalid("match", err.Error())
		}
		probe := opts
		probe.Col, probe.Row = 0, 0
		if _, err := tmux.FormatSGRMouseSequences(probe); err != nil {
			return nil, invalid("mouse", err.Error())
		}
	} else {
		if _, err := tmux.FormatSGRMouseSequences(opts); err != nil {
			return nil, invalid("mouse", err.Error())
		}
	}
	bound, err := s.Client.Bind(ctx, opts.Session)
	if err != nil {
		return nil, s.sessionEndedFallback(opts.Session, err)
	}
	info, err := bound.Session(ctx, opts.Session)
	if err != nil {
		return nil, s.sessionEndedFallback(opts.Session, err)
	}
	if info.PaneDead {
		return nil, applicationError(&tmux.SessionEndedError{Session: opts.Session, ExitCode: info.ExitCode})
	}
	if err := s.checkWatcherGate(info); err != nil {
		return nil, err
	}
	if opts.Match == "" {
		if err := tmux.ValidateMouseBounds(opts, info.Cols, info.Rows); err != nil {
			return nil, invalid("mouse", err.Error())
		}
	}
	var reply mutationReply
	if err = s.rpc(ctx, info, "mouse", opts, &reply); err != nil {
		return nil, err
	}
	res, err := bound.Capture(ctx, tmux.CaptureOptions{Session: opts.Session, IncludeANSI: true, Settle: opts.Settle, WaitFor: opts.WaitFor, WaitForNew: opts.WaitForNew, WaitForGone: opts.WaitForGone, BaselineText: &reply.Baseline, Timeout: opts.Timeout, Scrollback: opts.Scrollback, Styles: opts.Styles})
	if err != nil && (errors.Is(err, tmux.ErrSessionEnded) || errors.Is(err, tmux.ErrWaitTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		err = applicationError(err)
	}
	if dir, dirErr := runtimeDir(s.Client.Socket, info.ID); dirErr == nil {
		evType, summary := formatMouseEvent(opts)
		recErr := recordToBinding(dir, info.ID, recorder.EventOptions{
			Type:     evType,
			Summary:  summary,
			JobID:    opts.JobID,
			Snapshot: res,
		})
		if res != nil && recErr != nil {
			res.RecordingError = recErr.Error()
		}
	}
	if res != nil {
		res.Protection = info.Protection
		if wc, wcErr := bound.WatcherCount(ctx, opts.Session); wcErr == nil {
			res.Watchers = wc
		}
		if paged, pageErr := s.paginateCaptureResult(ctx, info.ID, res, opts.MaxBytes); pageErr != nil {
			return nil, pageErr
		} else {
			res = paged
		}
	}
	return res, err
}
func (s *Service) Wait(ctx context.Context, opts tmux.WaitOptions) (*tmux.CaptureResult, error) {
	if err := validateObservation(opts.WaitFor, opts.WaitForNew, opts.WaitForGone, opts.Settle, opts.Timeout, opts.Scrollback); err != nil {
		return nil, err
	}
	if err := ValidateMaxBytes(opts.MaxBytes); err != nil {
		return nil, err
	}
	if opts.For < 0 {
		return nil, invalid("for", "must be nonnegative")
	}
	if opts.For > 24*time.Hour {
		return nil, invalid("for", "must not exceed 24 hours")
	}
	bound, err := s.Client.Bind(ctx, opts.Session)
	if err != nil {
		return nil, s.sessionEndedFallback(opts.Session, err)
	}
	info, err := bound.Session(ctx, opts.Session)
	if err != nil {
		return nil, s.sessionEndedFallback(opts.Session, err)
	}
	result, err := bound.Wait(ctx, opts)
	if err != nil && (errors.Is(err, tmux.ErrSessionEnded) || errors.Is(err, tmux.ErrWaitTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		err = applicationError(err)
	}
	if result != nil {
		result.Protection = info.Protection
		if wc, wcErr := bound.WatcherCount(ctx, opts.Session); wcErr == nil {
			result.Watchers = wc
		}
		if hookErr := s.observed(info.ID, "wait"); hookErr != nil && err == nil {
			err = hookErr
		}
		if dir, dirErr := runtimeDir(s.Client.Socket, info.ID); dirErr == nil {
			if recErr := recordToBinding(dir, info.ID, recorder.EventOptions{
				Type:     "wait",
				Summary:  formatWaitSummary(opts),
				Snapshot: result,
			}); recErr != nil {
				result.RecordingError = recErr.Error()
			}
		}
		if paged, pageErr := s.paginateCaptureResult(ctx, info.ID, result, opts.MaxBytes); pageErr != nil {
			return nil, pageErr
		} else {
			result = paged
		}
	}
	return result, err
}
func (s *Service) Capture(ctx context.Context, opts tmux.CaptureOptions) (*tmux.CaptureResult, error) {
	if err := ValidateMaxBytes(opts.MaxBytes); err != nil {
		return nil, err
	}
	if opts.Cursor != "" {
		if err := ValidateContinuation(opts.Cursor, opts.Scrollback, opts.WaitFor, opts.WaitForNew, opts.WaitForGone, opts.Settle, opts.Styles, opts.Trim, opts.Region, false); err != nil {
			return nil, err
		}
		return s.ContinueCapture(ctx, opts.Session, opts.Cursor, opts.MaxBytes)
	}
	if err := validateObservation(opts.WaitFor, opts.WaitForNew, opts.WaitForGone, opts.Settle, opts.Timeout, opts.Scrollback); err != nil {
		return nil, err
	}
	bound, err := s.Client.Bind(ctx, opts.Session)
	if err != nil {
		return nil, s.sessionEndedFallback(opts.Session, err)
	}
	info, err := bound.Session(ctx, opts.Session)
	if err != nil {
		return nil, s.sessionEndedFallback(opts.Session, err)
	}
	cropRegion, err := tmux.ValidateTextRegion(opts.Region, info.Cols, info.Rows, opts.Scrollback)
	if err != nil {
		return nil, invalid("region", err.Error())
	}
	result, err := bound.Capture(ctx, opts)
	if err != nil && (errors.Is(err, tmux.ErrSessionEnded) || errors.Is(err, tmux.ErrWaitTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		err = applicationError(err)
	}
	if result != nil {
		result.Protection = info.Protection
		if wc, wcErr := bound.WatcherCount(ctx, opts.Session); wcErr == nil {
			result.Watchers = wc
		}
		if cropRegion != nil {
			result.Text = tmux.CropTextRegion(result.Text, cropRegion)
		}
		if opts.Trim {
			result.Text = tmux.TrimBorderAndBlankLines(result.Text)
		}
		if hookErr := s.observed(info.ID, "capture"); hookErr != nil && err == nil {
			err = hookErr
		}
		if dir, dirErr := runtimeDir(s.Client.Socket, info.ID); dirErr == nil {
			if recErr := recordToBinding(dir, info.ID, recorder.EventOptions{
				Type:     "capture",
				Summary:  formatCaptureSummary(opts),
				Snapshot: result,
			}); recErr != nil {
				result.RecordingError = recErr.Error()
			}
		}
		if paged, pageErr := s.paginateCaptureResult(ctx, info.ID, result, opts.MaxBytes); pageErr != nil {
			return nil, pageErr
		} else {
			result = paged
		}
	}
	return result, err
}

func invalid(field, message string) error {
	return &Error{Code: "invalid_argument", Message: fmt.Sprintf("%s: %s", field, message)}
}

func (s *Service) observed(id, kind string) error {
	dir, err := runtimeDir(s.Client.Socket, id)
	if err != nil {
		return err
	}
	return publishEvent(dir, id, kind, "")
}
