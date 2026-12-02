package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adev/taimux/internal/recorder"
)

func TestCLIRecordingPreservesRunsAndUnrecordedReuse(t *testing.T) {
	requireUnixSocketForCLI(t)
	for _, name := range []string{"dev", "/"} {
		t.Run(name, func(t *testing.T) {
			socket := fmt.Sprintf("taimux-preserve-rec-%d", time.Now().UnixNano())
			run := func(args ...string) string {
				t.Helper()
				out, stderr, err := executeCLI(append([]string{"--socket", socket}, args...)...)
				if err != nil {
					t.Fatalf("CLI %q: %v (%s)", args, err, stderr)
				}
				return out
			}
			t.Cleanup(func() { _, _, _ = executeCLI("--socket", socket, "kill", "--all") })
			parent := t.TempDir()
			root := filepath.Join(parent, "recordings")
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			markers := []string{filepath.Join(root, "keep.txt"), filepath.Join(parent, "sibling.txt")}
			for _, marker := range markers {
				if err := os.WriteFile(marker, []byte("preserve"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var firstRunID string
			var previous *recorder.Recorder
			var previousEvents []byte
			for _, label := range []string{"FIRST_RUN", "SECOND_RUN"} {
				run("start", name, "--record", "--record-dir", root, "--", "/bin/sh")
				run("exec", name, "echo "+label)
				current, err := recorder.FindSession(root, name)
				if err != nil {
					t.Fatal(err)
				}
				if firstRunID == "" {
					firstRunID = current.Meta.RunID
				}
				if previous != nil && previous.Dir == current.Dir {
					t.Fatal("restart reused the previous recording directory")
				}
				var events []recorder.Event
				if err := json.Unmarshal([]byte(run("log", name, "--format", "json")), &events); err != nil {
					t.Fatal(err)
				}
				hasExec := false
				for _, ev := range events {
					if ev.Type == "exec" && ev.Summary == "echo "+label {
						hasExec = true
					}
				}
				if !hasExec {
					t.Fatalf("active log did not use allocated run: %+v", events)
				}
				run("kill", name)
				waitForRecordingExit(t, current)
				if previous != nil {
					data, err := os.ReadFile(filepath.Join(previous.Dir, "events.jsonl"))
					if err != nil || string(data) != string(previousEvents) {
						t.Fatalf("restart changed previous recording: %q, %v", data, err)
					}
				}
				previous = current
				previousEvents, err = os.ReadFile(filepath.Join(current.Dir, "events.jsonl"))
				if err != nil {
					t.Fatal(err)
				}
			}
			log := run("log", name, "--record-dir", root, "--format", "json")
			if !strings.Contains(log, "SECOND_RUN") || strings.Contains(log, "FIRST_RUN") {
				t.Fatalf("post-exit log did not select latest run: %s", log)
			}
			html := filepath.Join(parent, "replay.html")
			run("replay", name, "--record-dir", root, "--html", html)
			data, err := os.ReadFile(html)
			if err != nil || !strings.Contains(string(data), "SECOND_RUN") || strings.Contains(string(data), "FIRST_RUN") {
				t.Fatalf("post-exit replay did not select latest run: %v", err)
			}
			// Explicit --run selects the retained earlier run for both log and replay.
			oldLog := run("log", name, "--record-dir", root, "--run", firstRunID, "--format", "json")
			if !strings.Contains(oldLog, "FIRST_RUN") || strings.Contains(oldLog, "SECOND_RUN") {
				t.Fatalf("explicit --run log did not select first run %s: %s", firstRunID, oldLog)
			}
			oldHTML := filepath.Join(parent, "replay-old.html")
			run("replay", name, "--record-dir", root, "--run", firstRunID, "--html", oldHTML)
			oldData, err := os.ReadFile(oldHTML)
			if err != nil || !strings.Contains(string(oldData), "FIRST_RUN") || strings.Contains(string(oldData), "SECOND_RUN") {
				t.Fatalf("explicit --run replay did not select first run %s: %v", firstRunID, err)
			}
			// Passing the same output root must not opt an unrecorded session in
			// by finding and appending to a historical recording.
			run("start", name, "--record=false", "--record-dir", root, "--", "/bin/sh")
			run("exec", name, "echo UNRECORDED_ACTION")
			run("kill", name)
			data, err = os.ReadFile(filepath.Join(previous.Dir, "events.jsonl"))
			if err != nil || string(data) != string(previousEvents) {
				t.Fatalf("unrecorded session changed prior history: %q, %v", data, err)
			}
			for _, marker := range markers {
				if data, err := os.ReadFile(marker); err != nil || string(data) != "preserve" {
					t.Fatalf("existing file changed: %q, %v", data, err)
				}
			}
		})
	}
}

func waitForRecordingExit(t *testing.T, rec *recorder.Recorder) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		events, err := rec.ReadEvents()
		if err == nil && len(events) > 0 {
			last := events[len(events)-1].Type
			if last == "kill" || last == "session_exit" {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("recording sampler did not observe session exit")
}

func TestCLILegacyRecordingIsReadOnlyOnUnrecordedReuse(t *testing.T) {
	requireUnixSocketForCLI(t)
	work := t.TempDir()
	t.Chdir(work)
	if err := os.WriteFile(".taimux.yaml", []byte("recording:\n  enabled: false\n  output_dir: recordings\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(work, "recordings", "dev")
	if err := os.MkdirAll(filepath.Join(legacy, "frames"), 0o700); err != nil {
		t.Fatal(err)
	}
	history := []byte("{\"seq\":1,\"type\":\"exec\",\"summary\":\"LEGACY_HISTORY\"}\n")
	meta := []byte(`{"session":"dev","cols":80,"rows":24,"start_unix_ms":1}`)
	for name, data := range map[string][]byte{"meta.json": meta, "events.jsonl": history} {
		if err := os.WriteFile(filepath.Join(legacy, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	socket := fmt.Sprintf("taimux-legacy-rec-%d", time.Now().UnixNano())
	run := func(args ...string) string {
		t.Helper()
		out, stderr, err := executeCLI(append([]string{"--socket", socket}, args...)...)
		if err != nil {
			t.Fatalf("CLI %q: %v (%s)", args, err, stderr)
		}
		return out
	}
	t.Cleanup(func() { _, _, _ = executeCLI("--socket", socket, "kill", "--all") })
	if out := run("log", "dev", "--format", "json"); !strings.Contains(out, "LEGACY_HISTORY") {
		t.Fatalf("legacy log lookup failed: %s", out)
	}
	html := filepath.Join(work, "legacy-replay.html")
	run("replay", "dev", "--html", html)
	if data, err := os.ReadFile(html); err != nil || !strings.Contains(string(data), "LEGACY_HISTORY") {
		t.Fatalf("legacy replay lookup failed: %v", err)
	}
	exports := t.TempDir()
	t.Setenv("TMPDIR", exports)
	t.Setenv("TMP", exports)
	t.Setenv("TEMP", exports)
	legacyExport := filepath.Join(legacy, "replay.html")
	if err := os.WriteFile(legacyExport, []byte("preserve legacy export"), 0o600); err != nil {
		t.Fatal(err)
	}
	var result struct {
		HTMLPath string `json:"html_path"`
	}
	if err := json.Unmarshal([]byte(run("replay", "dev", "--format", "json")), &result); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(result.HTMLPath); err != nil || !strings.Contains(string(data), "LEGACY_HISTORY") {
		t.Fatalf("default replay did not report a usable HTML path: %v", err)
	}
	if data, err := os.ReadFile(legacyExport); err != nil || string(data) != "preserve legacy export" {
		t.Fatalf("default replay changed existing legacy export: %q, %v", data, err)
	}
	run("start", "dev", "--record=false", "--", "/bin/sh")
	run("exec", "dev", "echo MUST_NOT_BE_RECORDED")
	run("capture", "dev")
	run("kill", "dev")
	for name, want := range map[string][]byte{"meta.json": meta, "events.jsonl": history} {
		if data, err := os.ReadFile(filepath.Join(legacy, name)); err != nil || string(data) != string(want) {
			t.Fatalf("legacy %s changed on unrecorded name reuse: %q, %v", name, data, err)
		}
	}
}
