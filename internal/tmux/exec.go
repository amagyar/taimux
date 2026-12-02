package tmux

import (
	"errors"
	"time"
)

// ExecOptions configures synchronous command execution in a session.
type ExecOptions struct {
	Session       string
	Command       string
	Timeout       time.Duration
	KillOnTimeout bool
}

// ExecResult holds the isolated output and exit status of an executed command.
type ExecResult struct {
	Session          string `json:"session"`
	Command          string `json:"command"`
	Output           string `json:"output"`
	ExitCode         int    `json:"exit_code"`
	TimedOut         bool   `json:"timed_out,omitempty"`
	JobID            string `json:"job_id,omitempty"`
	State            string `json:"state,omitempty"`
	Reason           string `json:"reason,omitempty"`
	NextOffset       int64  `json:"next_offset,omitempty"`
	HasMore          bool   `json:"has_more,omitempty"`
	OutputIncomplete bool   `json:"output_incomplete,omitempty"`
	RecordingError   string `json:"recording_error,omitempty"`
}

// ErrExecTimeout is returned when a synchronous command exceeds its timeout.
var ErrExecTimeout = errors.New("command execution timed out")
