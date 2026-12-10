package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestCLIRecordingPreservesRunsAndUnrecordedReuse(t *testing.T) {
	requireUnixSocketForCLI(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, name := range []string{"dev", "/"} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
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
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, _, err := executeCLI("trust", "."); err != nil {
		t.Fatalf("trust temp dir: %v", err)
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

func TestRecordDaemonExitsCleanlyOnSIGTERM(t *testing.T) {
	requireUnixSocketForCLI(t)
	ctx := context.Background()
	socket := fmt.Sprintf("taimux-daemon-sigterm-%d", time.Now().UnixNano())
	client, err := tmux.NewClient("", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.KillAll(ctx) })

	info, err := client.Start(ctx, tmux.StartOptions{
		Name:    "sigterm-demo",
		Cols:    80,
		Rows:    24,
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatal(err)
	}

	recRoot := t.TempDir()
	rec, err := recorder.InitRun(recRoot, recorder.InitOptions{
		Namespace:  socket,
		SessionID:  info.ID,
		Session:    info.Name,
		Cols:       info.Cols,
		Rows:       info.Rows,
		IntervalMs: 25,
	})
	if err != nil {
		t.Fatal(err)
	}

	binPath := filepath.Join(t.TempDir(), "taimux")
	build := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	daemon := exec.Command(
		binPath,
		"--socket", socket,
		"__record-daemon",
		"--session", info.Name,
		"--session-id", info.ID,
		"--dir", rec.Dir,
		"--interval-ms", "25",
	)
	daemon.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := daemon.Start(); err != nil {
		t.Fatalf("start __record-daemon: %v", err)
	}
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- daemon.Wait()
	}()
	t.Cleanup(func() {
		if daemon.Process != nil {
			_ = daemon.Process.Kill()
		}
		select {
		case <-waitCh:
		case <-time.After(2 * time.Second):
		}
	})

	// Wait until the daemon has committed at least one frame event.
	deadline := time.Now().Add(3 * time.Second)
	for {
		events, err := rec.ReadEvents()
		if err == nil && len(events) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for __record-daemon to commit initial frame")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Send SIGTERM and verify clean exit (status 0, not terminated by uncaught signal).
	if err := daemon.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signal SIGTERM: %v", err)
	}
	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("__record-daemon did not exit cleanly on SIGTERM: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for __record-daemon to exit after SIGTERM")
	}

	reopened, err := recorder.OpenSession(rec.Dir)
	if err != nil {
		t.Fatalf("OpenSession after SIGTERM: %v", err)
	}
	events, err := reopened.ReadEvents()
	if err != nil {
		t.Fatalf("events.jsonl corrupted after SIGTERM: %v", err)
	}
	if len(events) == 0 {
		t.Fatal("expected at least one committed event in events.jsonl")
	}
	for _, ev := range events {
		if ev.Frame != "" {
			if _, err := os.Stat(filepath.Join(rec.Dir, ev.Frame)); err != nil {
				t.Fatalf("event seq=%d references missing frame %q: %v", ev.Seq, ev.Frame, err)
			}
		}
	}
}

func TestCrossCWDRecordingLookupAndActionableMissingError(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	socket := fmt.Sprintf("taimux-crosscwd-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _, _ = executeCLI("--socket", socket, "kill", "--all")
	})

	startDir := t.TempDir()
	otherDir := t.TempDir()

	// Start a recorded session in startDir.
	startJSON, stderr, err := executeCLI(
		"--socket", socket,
		"start", "xdir",
		"--cols", "80", "--rows", "12",
		"-C", startDir,
		"--record",
		"--format", "json",
		"--", "/bin/sh",
	)
	if err != nil {
		t.Fatalf("start --record failed: %v (%s)", err, stderr)
	}
	var started struct {
		RecordingRunID string `json:"recording_run_id"`
		RecordingDir   string `json:"recording_dir"`
	}
	if err := json.Unmarshal([]byte(startJSON), &started); err != nil {
		t.Fatalf("unmarshal start JSON: %v (%s)", err, startJSON)
	}
	if started.RecordingRunID == "" {
		t.Fatalf("expected RecordingRunID, got %s", startJSON)
	}

	// Kill the session so it is no longer active.
	if _, stderr, err := executeCLI("--socket", socket, "kill", "xdir"); err != nil {
		t.Fatalf("kill xdir failed: %v (%s)", err, stderr)
	}

	// Switch to a completely different working directory without --record-dir.
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(otherDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// 1. `taimux log xdir` resolves from user-state index across cwds.
	logOut, stderr, err := executeCLI("--socket", socket, "log", "xdir")
	if err != nil {
		t.Fatalf("cross-cwd log failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(logOut, "start") {
		t.Fatalf("expected start event in cross-cwd log output, got:\n%s", logOut)
	}

	// 2. `taimux log xdir --run <id>` resolves across cwds too.
	logRunOut, stderr, err := executeCLI("--socket", socket, "log", "xdir", "--run", started.RecordingRunID)
	if err != nil {
		t.Fatalf("cross-cwd log --run failed: %v (%s)", err, stderr)
	}
	if !strings.Contains(logRunOut, "start") {
		t.Fatalf("expected start event in cross-cwd log --run output, got:\n%s", logRunOut)
	}

	// 3. `taimux replay xdir` resolves across cwds too.
	replayHTML := filepath.Join(t.TempDir(), "out.html")
	if _, stderr, err := executeCLI("--socket", socket, "replay", "xdir", "--html", replayHTML); err != nil {
		t.Fatalf("cross-cwd replay failed: %v (%s)", err, stderr)
	}
	if _, err := os.Stat(replayHTML); err != nil {
		t.Fatalf("expected replay HTML at %s: %v", replayHTML, err)
	}

	// 4. Missing recording returns actionable hint without raw lstat leak.
	_, _, missErr := executeCLI("--socket", socket, "log", "never-recorded")
	if missErr == nil {
		t.Fatalf("expected error for missing recording")
	}
	msg := missErr.Error()
	if !strings.Contains(msg, "--record") || !strings.Contains(msg, "--record-dir") || strings.Contains(msg, "lstat") {
		t.Fatalf("expected actionable --record/--record-dir hint without raw lstat, got: %q", msg)
	}
}
