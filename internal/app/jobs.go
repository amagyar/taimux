package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
)

const DefaultOutputLimit int64 = 256 << 20
const DefaultReadLimit = 64 << 10
const MaximumReadLimit = 1 << 20

type Job struct {
	ID               string     `json:"job_id"`
	SessionID        string     `json:"session_id"`
	Session          string     `json:"session"`
	Command          string     `json:"command"`
	State            string     `json:"state"`
	ExitCode         *int       `json:"exit_code"`
	Reason           string     `json:"reason,omitempty"`
	OutputIncomplete bool       `json:"output_incomplete"`
	OutputBytes      int64      `json:"output_bytes"`
	OutputLimit      int64      `json:"output_limit"`
	StartedAt        time.Time  `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at,omitempty"`
	RecordingError   string     `json:"recording_error,omitempty"`
}
type jobRecord struct {
	Job
	Nonce           string `json:"nonce"`
	ExchangeDir     string `json:"exchange_dir"`
	CancelRequested bool   `json:"cancel_requested"`
	PaneID          string `json:"pane_id"`
}
type SubmitOptions struct {
	Session     string `json:"session"`
	Command     string `json:"command"`
	OutputLimit int64  `json:"output_limit"`
}
type OutputOptions struct {
	Offset int64 `json:"offset"`
	Limit  int   `json:"limit"`
}
type JobOutput struct {
	JobID            string `json:"job_id"`
	State            string `json:"state"`
	ExitCode         *int   `json:"exit_code"`
	Text             string `json:"text"`
	Offset           int64  `json:"offset"`
	NextOffset       int64  `json:"next_offset"`
	BytesConsumed    int64  `json:"bytes_consumed"`
	HasMore          bool   `json:"has_more"`
	Truncated        bool   `json:"truncated"`
	OutputIncomplete bool   `json:"output_incomplete"`
	Normalization    string `json:"normalization"`
}

func token() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func splitJob(id string) (string, string, error) {
	parts := strings.Split(id, ".")
	if len(parts) != 2 || !validIdentity(parts[0]) || len(parts[1]) != 32 {
		return "", "", invalid("job_id", "invalid job identity")
	}
	if _, err := hex.DecodeString(parts[1]); err != nil {
		return "", "", invalid("job_id", "invalid job identity")
	}
	return parts[0], parts[1], nil
}
func jobPath(dir, id, suffix string) (string, error) {
	_, part, err := splitJob(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "jobs", part+suffix), nil
}
func atomicJSON(dir, name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return atomicFile(dir, name, data)
}
func atomicFile(dir, name string, data []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tmp := "pending-" + token()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = root.Rename(tmp, name); err != nil {
		return err
	}
	f, err = root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func storeJob(dir string, job *jobRecord) error {
	path, err := jobPath(dir, job.ID, ".json")
	if err != nil {
		return err
	}
	return atomicJSON(filepath.Dir(path), filepath.Base(path), job)
}
func loadJob(dir, id string) (*jobRecord, error) {
	path, err := jobPath(dir, id, ".json")
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, &Error{Code: "job_not_found", Message: fmt.Sprintf("job %q not found", id), JobID: id}
		}
		return nil, &Error{Code: "job_unavailable", Message: fmt.Sprintf("job %q state is unavailable", id), JobID: id}
	}
	var job jobRecord
	if err = json.Unmarshal(data, &job); err != nil {
		return nil, err
	}
	sessionID, _, _ := splitJob(id)
	if job.ID != id || job.SessionID != sessionID {
		return nil, fmt.Errorf("job identity mismatch")
	}
	return &job, nil
}

// SessionJobs returns a read-only snapshot of durable jobs recorded for
// (namespace, sessionID) without creating runtime directories or blocking
// controller operations.
func SessionJobs(namespace, sessionID string) ([]Job, error) {
	dir, err := existingRuntimeDir(namespace, sessionID)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	jobsDir := filepath.Join(dir, "jobs")
	entries, err := os.ReadDir(jobsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var jobs []Job
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(jobsDir, entry.Name()))
		if err != nil {
			continue
		}
		var rec jobRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			continue
		}
		if rec.SessionID != sessionID || rec.ID == "" {
			continue
		}
		jobs = append(jobs, rec.Job)
	}
	return jobs, nil
}
func (s *Service) Submit(ctx context.Context, opts SubmitOptions) (*Job, error) {
	if strings.TrimSpace(opts.Command) == "" {
		return nil, invalid("command", "cannot be empty")
	}
	if opts.OutputLimit == 0 {
		opts.OutputLimit = s.OutputLimit
	}
	if opts.OutputLimit == 0 {
		opts.OutputLimit = DefaultOutputLimit
	}
	if opts.OutputLimit < 1 || opts.OutputLimit > 1<<40 {
		return nil, invalid("output_limit", "must be between 1 and 1099511627776")
	}
	info, err := s.Session(ctx, opts.Session)
	if err != nil {
		return nil, err
	}
	if err := s.checkWatcherGate(info); err != nil {
		return nil, err
	}
	var job Job
	if err = s.rpc(ctx, info, "submit", opts, &job); err != nil {
		return nil, err
	}
	return &job, nil
}
func (s *Service) jobLocation(id string) (string, *jobRecord, error) {
	sessionID, _, err := splitJob(id)
	if err != nil {
		return "", nil, err
	}
	dir, err := existingRuntimeDir(s.Client.Socket, sessionID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, &Error{Code: "job_not_found", Message: fmt.Sprintf("job %q not found", id), JobID: id}
		}
		return "", nil, &Error{Code: "job_unavailable", Message: fmt.Sprintf("job %q state is unavailable", id), JobID: id}
	}
	job, err := loadJob(dir, id)
	return dir, job, err
}
func (s *Service) Status(ctx context.Context, id string) (*Job, error) {
	dir, record, err := s.jobLocation(id)
	if err != nil {
		return nil, err
	}
	if terminationAffects(dir, record) {
		record.State = "interrupted"
		record.ExitCode = nil
		record.Reason = "session_terminated"
		record.OutputIncomplete = true
		return &record.Job, nil
	}
	if record.State == "running" || record.State == "interrupted" {
		info, resolveErr := s.Session(ctx, record.Session)
		if resolveErr != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if resolveErr == nil && info.ID == record.SessionID {
			var job Job
			if err = s.rpc(ctx, info, "status", struct {
				JobID string `json:"job_id"`
			}{id}, &job); err != nil {
				if ctx.Err() == nil {
					current, resolveErr := s.Session(ctx, record.Session)
					if resolveErr != nil || current.ID != record.SessionID {
						return s.Status(ctx, id)
					}
				}
				return nil, err
			}
			if terminationAffects(dir, &jobRecord{Job: job}) {
				job.State = "interrupted"
				job.ExitCode = nil
				job.Reason = "session_terminated"
				job.OutputIncomplete = true
			}
			return &job, nil
		}
		// No live controller can own this incarnation. Completed records are
		// untouched, and uncertain work is never submitted again.
		if record.State == "running" || record.State == "interrupted" {
			unlock, err := lockFile(ctx, filepath.Join(dir, "reconcile.lock"))
			if err != nil {
				return nil, err
			}
			defer unlock()
			record, err = loadJob(dir, id)
			if err != nil {
				return nil, err
			}
			failure, _ := jobPath(dir, id, ".failure")
			failureBytes, failureErr := os.ReadFile(failure)
			if failureErr != nil {
				if limitMarker, err := jobPath(dir, id, ".limit-exceeded"); err == nil {
					failureBytes, failureErr = os.ReadFile(limitMarker)
				}
			}
			if record.State == "running" || failureErr == nil {
				record.State = "interrupted"
				record.Reason = "session_ended"
				if failureErr == nil {
					record.State = "failed"
					record.Reason = strings.TrimSpace(string(failureBytes))
				}
				record.OutputIncomplete = true
				now := time.Now().UTC()
				record.FinishedAt = &now
				if err = storeJob(dir, record); err != nil {
					return nil, err
				}
			}
		}
	}
	job := record.Job
	if path, err := jobPath(dir, id, ".raw"); err == nil {
		if st, err := os.Stat(path); err == nil {
			job.OutputBytes = st.Size()
		}
	}
	return &job, nil
}
func (s *Service) WaitJob(ctx context.Context, id string, timeout time.Duration) (*Job, error) {
	if timeout < 0 || timeout > 24*time.Hour {
		return nil, invalid("timeout", "must be between 0 and 24 hours")
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var last *Job
	for {
		job, err := s.Status(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return last, observationError(ctx.Err(), id)
			}
			return last, err
		}
		last = job
		if job.State != "running" {
			return job, nil
		}
		select {
		case <-ctx.Done():
			return last, observationError(ctx.Err(), id)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func observationError(err error, id string) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{
			Code:    "observation_timeout",
			Message: fmt.Sprintf("timed out waiting for job %q; job may still be running (use job status, output, wait, or cancel)", id),
			JobID:   id,
			State:   "running",
			Cause:   err,
		}
	}
	return &Error{
		Code:    "observation_cancelled",
		Message: fmt.Sprintf("observation cancelled for job %q; job may still be running (use job status, output, wait, or cancel)", id),
		JobID:   id,
		State:   "running",
		Cause:   err,
	}
}
func (s *Service) Cancel(ctx context.Context, id string) (*Job, error) {
	_, record, err := s.jobLocation(id)
	if err != nil {
		return nil, err
	}
	info, err := s.Session(ctx, record.Session)
	if err != nil || info.ID != record.SessionID {
		return s.Status(ctx, id)
	}
	var job Job
	err = s.rpc(ctx, info, "cancel", struct {
		JobID string `json:"job_id"`
	}{id}, &job)
	return &job, err
}
func (s *Service) Output(ctx context.Context, id string, opts OutputOptions) (*JobOutput, error) {
	if opts.Offset < 0 {
		return nil, invalid("offset", "must be nonnegative")
	}
	if opts.Limit == 0 {
		opts.Limit = DefaultReadLimit
	}
	if opts.Limit < 1 || opts.Limit > MaximumReadLimit {
		return nil, invalid("limit", "must be between 1 and 1048576 bytes (default 65536)")
	}
	job, err := s.Status(ctx, id)
	if err != nil {
		return nil, err
	}
	dir, _, err := s.jobLocation(id)
	if err != nil {
		return nil, err
	}
	path, _ := jobPath(dir, id, ".raw")
	result := &JobOutput{JobID: id, State: job.State, ExitCode: job.ExitCode, Offset: opts.Offset, NextOffset: opts.Offset, OutputIncomplete: job.OutputIncomplete, Normalization: "pty-newlines-ansi-stripped-invalid-utf8-replaced"}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if opts.Offset > st.Size() {
		return nil, invalid("offset", "exceeds retained output")
	}
	data := make([]byte, opts.Limit*4+4096)
	n, err := f.ReadAt(data, opts.Offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	text, consumed, err := normalizeOutput(data[:n], opts.Limit, opts.Offset+int64(n) >= st.Size())
	if err != nil {
		var appErr *Error
		if errors.As(err, &appErr) {
			appErr.JobID = id
		}
		return nil, err
	}
	result.Text = text
	result.BytesConsumed = int64(consumed)
	result.NextOffset += int64(consumed)
	result.HasMore = result.NextOffset < st.Size()
	result.Truncated = result.HasMore || job.OutputIncomplete
	return result, nil
}

func normalizeOutput(data []byte, limit int, eof bool) (string, int, error) {
	var out strings.Builder
	i := 0
	for i < len(data) {
		if data[i] == 0x1b {
			end := i + 1
			if end >= len(data) {
				if eof {
					i = end
				}
				break
			}
			switch data[end] {
			case '[':
				end++
				for end < len(data) && !(data[end] >= 0x40 && data[end] <= 0x7e) {
					end++
				}
				if end < len(data) {
					end++
				} else if !eof {
					if end-i > 4096 {
						return out.String(), i, &Error{Code: "output_normalization_failed", Message: "terminal control sequence exceeds the bounded read window; increase limit or inspect retained raw output"}
					}
					return out.String(), i, nil
				}
			case ']':
				end++
				for end < len(data) && data[end] != 7 && !(data[end] == 0x1b && end+1 < len(data) && data[end+1] == '\\') {
					end++
				}
				if end < len(data) {
					if data[end] == 7 {
						end++
					} else {
						end += 2
					}
				} else if !eof {
					if end-i > 4096 {
						return out.String(), i, &Error{Code: "output_normalization_failed", Message: "terminal control sequence exceeds the bounded read window; increase limit or inspect retained raw output"}
					}
					return out.String(), i, nil
				}
			default:
				end++
			}
			i = end
			continue
		}
		n := 1
		value := ""
		if data[i] == '\r' {
			if i+1 < len(data) && data[i+1] == '\n' {
				value = "\n"
				n = 2
			} else if i+1 == len(data) && !eof {
				break
			} else {
				i++
				continue
			}
		} else if data[i] < 32 && data[i] != '\n' && data[i] != '\t' {
			i++
			continue
		} else {
			if !utf8.FullRune(data[i:]) && !eof {
				break
			}
			r, size := utf8.DecodeRune(data[i:])
			n = size
			value = string(r)
		}
		if out.Len()+len(value) > limit {
			if out.Len() == 0 {
				return "", 0, invalid("limit", "too small for the next UTF-8 rune")
			}
			break
		}
		out.WriteString(value)
		i += n
	}
	return out.String(), i, nil
}

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
func isSupportedShell(command string) bool {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return false
	}
	name := strings.Trim(fields[0], "'\"")
	switch strings.TrimPrefix(filepath.Base(name), "-") {
	case "sh", "bash", "zsh", "dash":
		return true
	}
	return false
}

func (c *controller) checkShell(ctx context.Context) (*tmux.RuntimePane, error) {
	pane, err := c.client.RuntimePane(ctx, c.info.Name)
	if err != nil {
		return nil, err
	}
	if isSupportedShell(pane.Command) {
		return pane, nil
	}
	return nil, &Error{Code: "unsupported_shell", Message: fmt.Sprintf("requires an idle sh/bash/zsh shell (foreground: %q); use send for TUIs and REPLs", strings.TrimSpace(pane.Command))}
}

func (c *controller) checkStartupShell(ctx context.Context, startup bool) (*tmux.RuntimePane, error) {
	deadline := time.Now().Add(2 * time.Second)
	for {
		pane, err := c.client.RuntimePane(ctx, c.info.Name)
		if err != nil {
			return nil, err
		}
		if isSupportedShell(pane.Command) {
			return pane, nil
		}
		canSettle := startup &&
			(strings.TrimSpace(pane.StartCommand) == "" || isSupportedShell(pane.StartCommand)) &&
			(pane.Session.CreatedAt.IsZero() || time.Since(pane.Session.CreatedAt) < 10*time.Second)
		if !canSettle || !time.Now().Before(deadline) {
			return nil, &Error{Code: "unsupported_shell", Message: fmt.Sprintf("requires an idle sh/bash/zsh shell (foreground: %q); use send for TUIs and REPLs", strings.TrimSpace(pane.Command))}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (c *controller) ready(ctx context.Context) error {
	var adapter struct {
		Lease string `json:"lease"`
	}
	data, readErr := os.ReadFile(filepath.Join(c.dir, "adapter.json"))
	initialize := os.IsNotExist(readErr)
	if initialize {
		adapter.Lease = token()
	} else if readErr != nil {
		return readErr
	} else if err := json.Unmarshal(data, &adapter); err != nil {
		return err
	}
	pane, err := c.checkStartupShell(ctx, initialize)
	if err != nil {
		return err
	}
	nonce := token()
	path := filepath.Join(pane.ExchangeDir, "ready-"+nonce)
	script := path + ".sh"
	preamble := ""
	if initialize {
		preamble = "__taimux_shell_lease=" + quote(adapter.Lease) + "\n"
	}
	probe := preamble + "printf '\\033[1A\\r\\033[2K'\nif [ \"${__taimux_shell_lease-}\" = " + quote(adapter.Lease) + " ]; then printf '%s\\n' " + quote(nonce) + "; else printf '%s\\n' replaced; fi > " + quote(path) + "\n"
	if err = os.WriteFile(script, []byte(probe), 0600); err != nil {
		return err
	}
	defer os.Remove(path)
	defer os.Remove(script)
	line := " . " + quote(script)
	if err = c.client.Inject(ctx, tmux.SendOptions{Session: c.info.Name, Text: &line, Enter: true}); err != nil {
		return err
	}
	wait := time.Second
	if initialize {
		wait = 3 * time.Second
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			if strings.TrimSpace(string(data)) == nonce {
				if initialize {
					if err = atomicJSON(c.dir, "adapter.json", adapter); err != nil {
						return err
					}
				}
				return nil
			}
			if strings.TrimSpace(string(data)) == "replaced" {
				return &Error{Code: "shell_replaced", Message: "managed shell lease was lost; restart the session before submitting commands"}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return &Error{Code: "shell_not_ready", Message: "shell did not acknowledge readiness; no command was submitted"}
}
func (c *controller) submit(ctx context.Context, opts SubmitOptions) (*Job, error) {
	if opts.Session != c.info.Name {
		return nil, invalid("session", "request targets a different session")
	}
	if strings.TrimSpace(opts.Command) == "" || opts.OutputLimit < 1 || opts.OutputLimit > 1<<40 {
		return nil, invalid("command", "nonempty command and positive output limit required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active != nil {
		return nil, &Error{Code: "session_busy", Message: "a job owns this pane", JobID: c.active.ID}
	}
	if err := c.startCollection(ctx); err != nil {
		return nil, &Error{Code: "storage_failure", Message: err.Error()}
	}
	if err := c.ready(ctx); err != nil {
		return nil, err
	}
	pane, err := c.client.RuntimePane(ctx, c.info.Name)
	if err != nil {
		return nil, err
	}
	job := &jobRecord{Job: Job{ID: c.info.ID + "." + token(), SessionID: c.info.ID, Session: c.info.Name, Command: opts.Command, State: "running", OutputLimit: opts.OutputLimit, StartedAt: time.Now().UTC()}, Nonce: token(), ExchangeDir: pane.ExchangeDir}
	job.PaneID = pane.PaneID
	_, short, _ := splitJob(job.ID)
	inner := filepath.Join(pane.ExchangeDir, short+".command.sh")
	wrapper := filepath.Join(pane.ExchangeDir, short+".wrapper.sh")
	done := filepath.Join(pane.ExchangeDir, short+".done")
	content := "HISTFILE=/dev/null; SAVEHIST=0; HISTFILESIZE=0\n" +
		"printf '\\033[1A\\r\\033[2K$ %s\\n' " + quote(strings.ReplaceAll(opts.Command, "\n", "; ")) + "\n" +
		"printf '\\033]777;taimux;%s;start\\007' " + quote(job.Nonce) + "\n" +
		". " + quote(inner) + "\n__taimux_ec=$?\n" +
		"printf '\\033]777;taimux;%s;end\\007' " + quote(job.Nonce) + "\n" +
		"printf '%s %s\\n' " + quote(job.Nonce) + " \"$__taimux_ec\" > " + quote(done+".tmp") + "\n" +
		"/bin/mv " + quote(done+".tmp") + " " + quote(done) + "\n"
	for path, data := range map[string]string{inner: opts.Command + "\n", wrapper: content} {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		_, writeErr := f.WriteString(data)
		closeErr := f.Close()
		if writeErr != nil {
			return nil, writeErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if err = storeJob(c.dir, job); err != nil {
		return nil, &Error{Code: "storage_failure", Message: err.Error()}
	}
	if err = atomicJSON(c.dir, "active.json", job); err != nil {
		return nil, &Error{Code: "storage_failure", Message: err.Error()}
	}
	c.active = job
	line := " . " + quote(wrapper)
	if err = c.client.Inject(ctx, tmux.SendOptions{Session: c.info.Name, Text: &line, Enter: true}); err != nil {
		job.State = "failed"
		job.Reason = "dispatch_failed"
		job.OutputIncomplete = true
		_ = storeJob(c.dir, job)
		c.active = nil
		return nil, err
	}
	if err = c.publish("submit", job.ID); err != nil {
		return nil, &Error{Code: "storage_failure", Message: err.Error(), JobID: job.ID}
	}
	snap, _ := c.client.Capture(ctx, tmux.CaptureOptions{Session: c.info.Name, IncludeANSI: true})
	if recErr := recordToBinding(c.dir, c.info.ID, recorder.EventOptions{
		Type:     "exec",
		Summary:  opts.Command,
		JobID:    job.ID,
		Snapshot: snap,
	}); recErr != nil {
		job.RecordingError = recErr.Error()
	}
	return &job.Job, nil
}

func (c *controller) refreshLocked(ended bool) error {
	job := c.active
	if job == nil {
		return nil
	}
	path, _ := jobPath(c.dir, job.ID, ".raw")
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
		job.OutputBytes = st.Size()
	}
	_, short, _ := splitJob(job.ID)
	failure, _ := jobPath(c.dir, job.ID, ".failure")
	if terminationAffects(c.dir, job) {
		job.State = "interrupted"
		job.ExitCode = nil
		job.Reason = "session_terminated"
		job.OutputIncomplete = true
		ended = true
	} else if data, err := os.ReadFile(failure); err == nil {
		job.State = "failed"
		job.Reason = strings.TrimSpace(string(data))
		job.OutputIncomplete = true
	} else if data, err := os.ReadFile(filepath.Join(job.ExchangeDir, short+".done")); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) == 2 && fields[0] == job.Nonce {
			if code, err := strconv.Atoi(fields[1]); err == nil {
				closed, _ := jobPath(c.dir, job.ID, ".closed")
				if _, err := os.Stat(closed); err == nil {
					job.ExitCode = &code
					job.State = "completed"
					job.Reason = ""
					job.OutputIncomplete = false
					if job.CancelRequested {
						job.State = "cancelled"
					}
				}
			}
		}
	} else if ended {
		limitMarker, _ := jobPath(c.dir, job.ID, ".limit-exceeded")
		if data, err := os.ReadFile(limitMarker); err == nil {
			job.State = "failed"
			job.Reason = strings.TrimSpace(string(data))
		} else {
			job.State = "interrupted"
			job.Reason = "session_ended"
		}
		job.OutputIncomplete = true
	}
	if job.State == "running" && commandReplacesShell(job.Command) {
		_, rawErr := os.Stat(path)
		if rawErr == nil && time.Since(job.StartedAt) >= 80*time.Millisecond || time.Since(job.StartedAt) >= 250*time.Millisecond {
			job.State = "interrupted"
			job.Reason = "shell_replaced"
			job.OutputIncomplete = true
		}
	}
	if job.State != "running" && (job.State != "interrupted" || job.Reason == "shell_replaced") || ended {
		now := time.Now().UTC()
		job.FinishedAt = &now
		if err := storeJob(c.dir, job); err != nil {
			return &Error{Code: "storage_failure", Message: err.Error(), JobID: job.ID}
		}
		if err := c.publish("job_"+job.State, job.ID); err != nil {
			return err
		}
		var snap *tmux.CaptureResult
		if !ended {
			snap, _ = c.client.Capture(context.Background(), tmux.CaptureOptions{Session: c.info.Name, IncludeANSI: true})
		}
		if recErr := recordJobCompletionOnce(c.dir, job, snap); recErr != nil {
			job.RecordingError = recErr.Error()
		}
		c.active = nil
	}
	return nil
}

func isShellAssignment(word string) bool {
	eq := strings.IndexByte(word, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		ch := word[i]
		if i == 0 && ch >= '0' && ch <= '9' {
			return false
		}
		if !(ch == '_' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

func isShellRedirection(word string) bool {
	i := 0
	for i < len(word) && word[i] >= '0' && word[i] <= '9' {
		i++
	}
	return i < len(word) && (word[i] == '<' || word[i] == '>')
}

func segmentReplacesShell(segment string) bool {
	var words []string
	var cur strings.Builder
	inSingle, inDouble, escaped, tokenStarted := false, false, false, false
	flush := func() {
		if tokenStarted {
			words = append(words, cur.String())
			cur.Reset()
			tokenStarted = false
		}
	}
	for i := 0; i < len(segment); i++ {
		ch := segment[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			tokenStarted = true
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			tokenStarted = true
			continue
		}
		if inDouble {
			if ch == '"' {
				inDouble = false
			} else if ch == '\\' && i+1 < len(segment) {
				escaped = true
			} else {
				cur.WriteByte(ch)
			}
			tokenStarted = true
			continue
		}
		switch ch {
		case '\\':
			escaped = true
			tokenStarted = true
		case '\'':
			inSingle = true
			tokenStarted = true
		case '"':
			inDouble = true
			tokenStarted = true
		case ' ', '\t', '\r':
			flush()
		default:
			cur.WriteByte(ch)
			tokenStarted = true
		}
	}
	flush()
	idx := 0
	for idx < len(words) && (isShellAssignment(words[idx]) || isShellRedirection(words[idx])) {
		idx++
	}
	if idx >= len(words) || words[idx] != "exec" {
		return false
	}
	idx++
	endOpts := false
	for idx < len(words) {
		w := words[idx]
		if isShellRedirection(w) {
			idx++
			continue
		}
		if !endOpts {
			if w == "--" {
				endOpts = true
				idx++
				continue
			}
			if w == "-a" {
				idx += 2
				continue
			}
			if strings.HasPrefix(w, "-") && len(w) > 1 {
				idx++
				continue
			}
		}
		return true
	}
	return false
}

func commandReplacesShell(command string) bool {
	inSingle, inDouble, escaped := false, false, false
	parenDepth := 0
	start := 0
	for i := 0; i < len(command); i++ {
		ch := command[i]
		if escaped {
			escaped = false
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '"' {
				inDouble = false
			} else if ch == '\\' {
				escaped = true
			}
			continue
		}
		switch ch {
		case '\\':
			escaped = true
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			parenDepth++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case ';', '\n':
			if parenDepth == 0 {
				if segmentReplacesShell(command[start:i]) {
					return true
				}
				start = i + 1
			}
		case '&':
			if parenDepth == 0 && i+1 < len(command) && command[i+1] == '&' {
				if segmentReplacesShell(command[start:i]) {
					return true
				}
				i++
				start = i + 1
			}
		case '|':
			if parenDepth == 0 && i+1 < len(command) && command[i+1] == '|' {
				if segmentReplacesShell(command[start:i]) {
					return true
				}
				i++
				start = i + 1
			}
		}
	}
	return parenDepth == 0 && segmentReplacesShell(command[start:])
}

func (c *controller) status(id string) (*Job, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.refreshLocked(false); err != nil {
		return nil, err
	}
	if c.active != nil && c.active.ID == id {
		copy := c.active.Job
		return &copy, nil
	}
	record, err := loadJob(c.dir, id)
	if err != nil {
		return nil, err
	}
	if path, err := jobPath(c.dir, id, ".raw"); err == nil {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			record.OutputBytes = st.Size()
		}
	}
	if terminationAffects(c.dir, record) {
		record.State = "interrupted"
		record.ExitCode = nil
		record.Reason = "session_terminated"
		record.OutputIncomplete = true
	}
	return &record.Job, nil
}
func (c *controller) cancelJob(ctx context.Context, id string) (*Job, error) {
	c.mu.Lock()
	if err := c.refreshLocked(false); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if c.active == nil || c.active.ID != id {
		c.mu.Unlock()
		job, err := c.status(id)
		if err == nil && job != nil && job.State == "interrupted" && job.Reason == "shell_replaced" {
			return job, &Error{Code: "shell_replaced", Message: "managed shell lease was lost; restart the session before submitting commands", JobID: id, State: "interrupted"}
		}
		return job, err
	}
	c.active.CancelRequested = true
	if err := storeJob(c.dir, c.active); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	c.mu.Unlock()
	if _, err := c.client.Send(ctx, tmux.SendOptions{Session: c.info.Name, Keys: []string{"C-c"}}); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		job, err := c.status(id)
		if err != nil {
			return nil, err
		}
		if job.State != "running" && job.State != "interrupted" {
			return job, nil
		}
		if job.State == "interrupted" && job.Reason == "shell_replaced" {
			return job, &Error{Code: "shell_replaced", Message: "managed shell lease was lost; restart the session before submitting commands", JobID: id, State: "interrupted"}
		}
		c.mu.Lock()
		if _, err := c.checkShell(ctx); err == nil {
			readyErr := c.ready(ctx)
			var appErr *Error
			if errors.As(readyErr, &appErr) && appErr.Code == "shell_replaced" && c.active != nil {
				c.active.State = "interrupted"
				c.active.Reason = "shell_replaced"
				c.active.OutputIncomplete = true
				now := time.Now().UTC()
				c.active.FinishedAt = &now
				_ = storeJob(c.dir, c.active)
				_ = c.publish("job_interrupted", id)
				_ = recordJobCompletionOnce(c.dir, c.active, nil)
				result := c.active.Job
				c.active = nil
				c.mu.Unlock()
				return &result, readyErr
			}
			if readyErr == nil && c.active != nil && c.active.ID == id {
				c.active.State = "cancelled"
				c.active.OutputIncomplete = true
				c.active.ExitCode = nil
				now := time.Now().UTC()
				c.active.FinishedAt = &now
				if err := storeJob(c.dir, c.active); err != nil {
					c.mu.Unlock()
					return nil, err
				}
				snap, _ := c.client.Capture(ctx, tmux.CaptureOptions{Session: c.info.Name, IncludeANSI: true})
				if recErr := recordJobCompletionOnce(c.dir, c.active, snap); recErr != nil {
					c.active.RecordingError = recErr.Error()
				}
				result := c.active.Job
				c.active = nil
				_ = c.publish("job_cancelled", id)
				c.mu.Unlock()
				return &result, nil
			}
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	job, _ := c.status(id)
	c.mu.Lock()
	if c.active != nil && c.active.ID == id {
		c.active.CancelRequested = false
		_ = storeJob(c.dir, c.active)
	}
	c.mu.Unlock()
	return job, &Error{Code: "cancellation_failed", Message: "job did not acknowledge interruption within two seconds; session was not killed", JobID: id, State: "running"}
}
