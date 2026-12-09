package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidationHelpersCoverage(t *testing.T) {
	// ValidateEnterDelay
	if err := ValidateEnterDelay(-time.Millisecond); err == nil {
		t.Fatalf("expected error for negative enter_delay")
	}
	if err := ValidateEnterDelay(25 * time.Hour); err == nil {
		t.Fatalf("expected error for enter_delay > 24h")
	}
	if err := ValidateEnterDelay(250 * time.Millisecond); err != nil {
		t.Fatalf("unexpected error for valid enter_delay: %v", err)
	}

	// ValidateMaxBytes
	if err := ValidateMaxBytes(-1); err == nil {
		t.Fatalf("expected error for negative max_bytes")
	}
	if err := ValidateMaxBytes(MaxCaptureMaxBytes + 1); err == nil {
		t.Fatalf("expected error for max_bytes > max")
	}
	if err := ValidateMaxBytes(0); err != nil {
		t.Fatalf("unexpected error for max_bytes=0: %v", err)
	}

	// ValidateContinuation conflicts
	if err := ValidateContinuation("", 10, "a", "b", "c", time.Second, true, true, "0,0,10,10", true); err != nil {
		t.Fatalf("empty cursor should not error: %v", err)
	}
	for name, err := range map[string]error{
		"scrollback":  ValidateContinuation("c1", 10, "", "", "", 0, false, false, "", false),
		"wait_for":    ValidateContinuation("c1", 0, "x", "", "", 0, false, false, "", false),
		"wait_for_new": ValidateContinuation("c1", 0, "", "x", "", 0, false, false, "", false),
		"wait_for_gone": ValidateContinuation("c1", 0, "", "", "x", 0, false, false, "", false),
		"settle":      ValidateContinuation("c1", 0, "", "", "", time.Millisecond, false, false, "", false),
		"styles":      ValidateContinuation("c1", 0, "", "", "", 0, true, false, "", false),
		"trim":        ValidateContinuation("c1", 0, "", "", "", 0, false, true, "", false),
		"region":      ValidateContinuation("c1", 0, "", "", "", 0, false, false, "0,0,10,10", false),
		"screenshot":  ValidateContinuation("c1", 0, "", "", "", 0, false, false, "", true),
	} {
		if err == nil {
			t.Fatalf("expected continuation conflict for %s", name)
		}
	}

	// validateObservation bounds
	for name, err := range map[string]error{
		"bad-regex":      validateObservation("[bad", "", "", 0, 0, 0),
		"neg-settle":     validateObservation("", "", "", -time.Second, 0, 0),
		"huge-settle":    validateObservation("", "", "", 25*time.Hour, 0, 0),
		"neg-timeout":    validateObservation("", "", "", 0, -time.Second, 0),
		"huge-timeout":   validateObservation("", "", "", 0, 25*time.Hour, 0),
		"neg-scrollback": validateObservation("", "", "", 0, 0, -1),
		"huge-scrollback": validateObservation("", "", "", 0, 0, 1000000),
	} {
		if err == nil {
			t.Fatalf("expected validateObservation error for %s", name)
		}
	}
}

func TestEventsAndTerminationAffects(t *testing.T) {
	dir := t.TempDir()
	sessID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	// Missing actions.jsonl returns nil, nil.
	ev, err := readEventsUnlocked(dir)
	if err != nil || len(ev) != 0 {
		t.Fatalf("expected empty events on missing file, got %v %v", ev, err)
	}

	// publishEvent "start" is idempotent when events already exist.
	if err := publishEvent(dir, sessID, "start", ""); err != nil {
		t.Fatal(err)
	}
	if err := publishEvent(dir, sessID, "start", ""); err != nil {
		t.Fatal(err)
	}
	if err := publishEvent(dir, sessID, "send", ""); err != nil {
		t.Fatal(err)
	}
	ev, err = readEventsUnlocked(dir)
	if err != nil || len(ev) != 2 || ev[0].Type != "start" || ev[1].Type != "send" {
		t.Fatalf("unexpected events after start idempotency: %+v %v", ev, err)
	}

	// Corrupt JSONL line returns error.
	if err := os.WriteFile(filepath.Join(dir, "actions.jsonl"), []byte("{corrupt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readEventsUnlocked(dir); err == nil {
		t.Fatalf("expected error on corrupt actions.jsonl")
	}

	// SessionEvents on nonexistent runtime dir returns nil, nil.
	if got, err := SessionEvents("taimux-no-such-ns", sessID); err != nil || len(got) != 0 {
		t.Fatalf("expected nil, nil for nonexistent SessionEvents, got %v %v", got, err)
	}

	// terminationAffects: missing intent -> false.
	job := &jobRecord{Job: Job{SessionID: sessID}}
	if terminationAffects(dir, job) {
		t.Fatalf("expected false with missing termination.intent")
	}

	// Corrupt termination.intent -> false.
	jobsDir := filepath.Join(dir, "jobs")
	_ = os.MkdirAll(jobsDir, 0o700)
	_ = os.WriteFile(filepath.Join(jobsDir, "termination.intent"), []byte("{bad"), 0o600)
	if terminationAffects(dir, job) {
		t.Fatalf("expected false for corrupt termination.intent")
	}

	now := time.Now().UTC()
	if err := atomicJSON(jobsDir, "termination.intent", terminationIntent{SessionID: sessID, At: now}); err != nil {
		t.Fatal(err)
	}
	// Wrong session ID -> false.
	if terminationAffects(dir, &jobRecord{Job: Job{SessionID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}) {
		t.Fatalf("expected false for mismatched SessionID")
	}
	// FinishedAt before intent.At -> false.
	before := now.Add(-time.Second)
	if terminationAffects(dir, &jobRecord{Job: Job{SessionID: sessID, FinishedAt: &before}}) {
		t.Fatalf("expected false when job finished before termination intent")
	}
	// FinishedAt after intent.At or nil -> true.
	after := now.Add(time.Second)
	if !terminationAffects(dir, &jobRecord{Job: Job{SessionID: sessID, FinishedAt: &after}}) {
		t.Fatalf("expected true when job finished after termination intent")
	}
	if !terminationAffects(dir, &jobRecord{Job: Job{SessionID: sessID}}) {
		t.Fatalf("expected true when job has nil FinishedAt")
	}
}
