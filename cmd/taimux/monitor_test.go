package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestTopCommandHelpAndAlias(t *testing.T) {
	for _, sub := range []string{"top", "monitor"} {
		var stdout, stderr bytes.Buffer
		cmd := newRootCmd()
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs([]string{sub, "--help"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s --help failed: %v", sub, err)
		}
		out := stdout.String()
		if !strings.Contains(out, "--interval") || !strings.Contains(out, "taimux top") {
			t.Fatalf("%s --help missing expected content:\n%s", sub, out)
		}
	}
}

func TestTopCommandRejectsNonTTYAndInvalidInterval(t *testing.T) {
	// Non-TTY stdin/stdout fails immediately with actionable message.
	var stdout, stderr bytes.Buffer
	cmd := newRootCmd()
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"top"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "interactive terminal (TTY)") {
		t.Fatalf("expected non-TTY error, got %v", err)
	}

	// Too-small --interval fails with validation error.
	cmd2 := newRootCmd()
	cmd2.SetIn(strings.NewReader(""))
	cmd2.SetOut(&stdout)
	cmd2.SetErr(&stderr)
	cmd2.SetArgs([]string{"top", "--interval", "10ms"})
	err2 := cmd2.Execute()
	if err2 == nil || !strings.Contains(err2.Error(), "at least 100ms") {
		t.Fatalf("expected interval validation error, got %v", err2)
	}
}
