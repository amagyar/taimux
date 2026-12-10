package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/tmux"
)

func TestSharedViewportBoundsStartAndResize(t *testing.T) {
	svc := New(&tmux.Client{Socket: "taimux-bounds-test"})
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		cols int
		rows int
	}{
		{"start-cols-too-high", MaxViewportCols + 1, 24},
		{"start-rows-too-high", 80, MaxViewportRows + 1},
		{"start-negative-cols", -1, 24},
		{"start-negative-rows", 80, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Start(ctx, tmux.StartOptions{Name: "app", Cols: tc.cols, Rows: tc.rows})
			var appErr *Error
			if !errors.As(err, &appErr) || appErr.Code != "invalid_argument" {
				t.Fatalf("expected invalid_argument for Start(%d,%d), got %v", tc.cols, tc.rows, err)
			}
		})
	}

	for _, tc := range []struct {
		name string
		cols int
		rows int
	}{
		{"resize-cols-too-high", MaxViewportCols + 1, 24},
		{"resize-rows-too-high", 80, MaxViewportRows + 1},
		{"resize-zero-cols", 0, 24},
		{"resize-zero-rows", 80, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Resize(ctx, "app", tc.cols, tc.rows)
			var appErr *Error
			if !errors.As(err, &appErr) || appErr.Code != "invalid_argument" {
				t.Fatalf("expected invalid_argument for Resize(%d,%d), got %v", tc.cols, tc.rows, err)
			}
		})
	}
}

func TestSanitizedJobNotFoundAndNonENOENT(t *testing.T) {
	dir := t.TempDir()
	jobID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.0123456789abcdef0123456789abcdef"

	// Missing job file returns sanitized job_not_found without host path.
	_, err := loadJob(dir, jobID)
	var appErr *Error
	if !errors.As(err, &appErr) || appErr.Code != "job_not_found" {
		t.Fatalf("expected job_not_found, got %v", err)
	}
	if strings.Contains(appErr.Message, dir) || strings.Contains(appErr.Message, "no such file") {
		t.Fatalf("job_not_found leaked host path or syscall text: %q", appErr.Message)
	}

	// Non-ENOENT error (directory in place of job file) is classified as job_unavailable, not job_not_found.
	jobsDir := filepath.Join(dir, "jobs")
	if err := os.MkdirAll(filepath.Join(jobsDir, "0123456789abcdef0123456789abcdef.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = loadJob(dir, jobID)
	appErr = nil
	if !errors.As(err, &appErr) || appErr.Code != "job_unavailable" {
		t.Fatalf("expected job_unavailable for directory read error, got %v", err)
	}
	if strings.Contains(appErr.Message, dir) {
		t.Fatalf("job_unavailable leaked host path: %q", appErr.Message)
	}

	// jobLocation for missing session runtime dir returns sanitized job_not_found.
	svc := New(&tmux.Client{Socket: "taimux-missing-ns-test"})
	_, _, err = svc.jobLocation("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.0123456789abcdef0123456789abcdef")
	appErr = nil
	if !errors.As(err, &appErr) || appErr.Code != "job_not_found" {
		t.Fatalf("expected job_not_found from jobLocation, got %v", err)
	}
	if strings.Contains(appErr.Message, "/tmp/") || strings.Contains(appErr.Message, "taimux-state-") {
		t.Fatalf("jobLocation leaked host state path: %q", appErr.Message)
	}
}

func TestApplicationAndObservationErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode string
	}{
		{"wait-timeout", tmux.ErrWaitTimeout, "wait_timeout"},
		{"ctx-deadline", context.DeadlineExceeded, "wait_timeout"},
		{"ctx-canceled", context.Canceled, "observation_cancelled"},
		{"exec-timeout", tmux.ErrExecTimeout, "exec_timeout"},
		{"already-exists", errors.New(`session "dev" already exists`), "session_already_exists"},
		{"invalid-char", errors.New(`session name cannot contain ':' or '.'`), "invalid_argument"},
		{"not-found", errors.New(`session "dev" does not exist`), "session_not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mapped := applicationError(tc.err)
			var appErr *Error
			if !errors.As(mapped, &appErr) || appErr.Code != tc.wantCode {
				t.Fatalf("applicationError(%v) = %v, want code %q", tc.err, mapped, tc.wantCode)
			}
			if !errors.Is(mapped, tc.err) {
				t.Fatalf("expected mapped error to unwrap to %v", tc.err)
			}
		})
	}

	timeoutErr := observationError(context.DeadlineExceeded, "s1.j1")
	var appErr *Error
	if !errors.As(timeoutErr, &appErr) || appErr.Code != "observation_timeout" || !strings.Contains(appErr.Message, "may still be running") {
		t.Fatalf("unexpected observation timeout error: %v", timeoutErr)
	}
	if !errors.Is(timeoutErr, context.DeadlineExceeded) {
		t.Fatalf("expected observationError to unwrap context.DeadlineExceeded")
	}

	svc := New(&tmux.Client{Socket: "taimux-wait-val"})
	if _, err := svc.Wait(context.Background(), tmux.WaitOptions{Session: "x", For: 25 * time.Hour}); err == nil || !strings.Contains(err.Error(), "24 hours") {
		t.Fatalf("expected 24 hours error for Wait.For > 24h, got %v", err)
	}
	if err := validateObservation("", "", "", 25*time.Hour, 0, 0); err == nil || !strings.Contains(err.Error(), "settle:") {
		t.Fatalf("expected settle field error for settle > 24h, got %v", err)
	}

	evType, summary := formatMouseEvent(tmux.MouseOptions{Action: tmux.MouseActionScroll, ScrollDirection: "down", Col: 4, Row: 5})
	if evType != "scroll" || summary != "scroll down (4,5) x3" {
		t.Fatalf("expected default scroll summary x3, got %q %q", evType, summary)
	}
}
