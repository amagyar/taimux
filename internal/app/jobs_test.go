package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/sandbox"
	"github.com/amagyar/taimux/internal/tmux"
)

func testService(t *testing.T) *Service {
	t.Helper()
	c, err := tmux.NewClient("", fmt.Sprintf("taimux-jobs-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.KillAll(context.Background()) })
	if _, err := c.Start(context.Background(), tmux.StartOptions{Name: "dev", WorkDir: t.TempDir(), Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	return New(c)
}

func TestJobOutputBeyondScrollbackAndUTF8(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "seq 1 60000; printf 'hé界🙂\\033[31mcolor\\033[0m'"})
	if err != nil {
		t.Fatal(err)
	}
	job, err = s.WaitJob(ctx, job.ID, 8*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "completed" || job.ExitCode == nil || *job.ExitCode != 0 {
		t.Fatalf("long job failed: %+v", job)
	}
	var all strings.Builder
	var offset int64
	for {
		page, err := s.Output(ctx, job.ID, OutputOptions{Offset: offset, Limit: 4096})
		if err != nil {
			t.Fatal(err)
		}
		all.WriteString(page.Text)
		if page.NextOffset <= offset && page.HasMore {
			t.Fatal("output cursor did not advance")
		}
		offset = page.NextOffset
		if !page.HasMore {
			break
		}
	}
	want := strings.Builder{}
	for i := 1; i <= 60000; i++ {
		want.WriteString(strconv.Itoa(i))
		want.WriteByte('\n')
	}
	want.WriteString("hé界🙂color")
	if all.String() != want.String() {
		got, expected := all.String(), want.String()
		index := 0
		for index < len(got) && index < len(expected) && got[index] == expected[index] {
			index++
		}
		t.Fatalf("lost output: got %d bytes, want %d; first difference at %d; got=%q want=%q; got tail=%q", all.Len(), want.Len(), index, got[max(0, index-30):min(len(got), index+100)], expected[max(0, index-30):min(len(expected), index+100)], got[max(0, len(got)-100):])
	}
	for _, opts := range []OutputOptions{{Limit: MaximumReadLimit + 1}, {Offset: -1}} {
		if _, err := s.Output(ctx, job.ID, opts); err == nil {
			t.Fatalf("invalid read options accepted: %+v", opts)
		}
	}
}

func TestProtectedJobUsesPolicyLocalCompletion(t *testing.T) {
	ctx := context.Background()
	c, err := tmux.NewClient("", fmt.Sprintf("taimux-protected-job-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.KillAll(ctx) })
	work := t.TempDir()
	if _, err = c.Start(ctx, tmux.StartOptions{Name: "dev", WorkDir: work, Command: []string{"/bin/sh"}, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work}}}); err != nil {
		t.Fatal(err)
	}
	s := New(c)
	res, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "export PROTECTED_JOB=yes; echo protected-output", Timeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("protected job: %v %+v", err, res)
	}
	if res.ExitCode != 0 || res.Output != "protected-output" {
		t.Fatalf("unexpected protected result: %+v", res)
	}
}

func TestJobCancelAndStorageLimit(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "printf before; sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	job, err = s.Cancel(ctx, job.ID)
	if err != nil {
		t.Fatalf("cancel: %v %+v", err, job)
	}
	if job.State != "cancelled" {
		t.Fatalf("cancel not verified: %+v", job)
	}
	job, err = s.Submit(ctx, SubmitOptions{Session: "dev", Command: "seq 1 60000", OutputLimit: 1024})
	if err != nil {
		t.Fatal(err)
	}
	job, err = s.WaitJob(ctx, job.ID, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "failed" || job.Reason != "output_limit_exceeded" || !job.OutputIncomplete {
		t.Fatalf("limit result: %+v", job)
	}
	page, err := s.Output(ctx, job.ID, OutputOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(page.Text, "1\n2\n") || page.NextOffset > 1024 {
		t.Fatalf("partial evidence lost: %+v", page)
	}
}

func TestHardOutputLimitStopsUnresponsiveProducer(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: `sh -c 'trap "" INT; while :; do printf 1234567890; done'`, OutputLimit: 1024})
	if err != nil {
		t.Fatal(err)
	}
	job, err = s.WaitJob(ctx, job.ID, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "failed" || job.Reason != "output_limit_exceeded" {
		t.Fatalf("hard cap was not enforced: %+v", job)
	}
	res, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "printf recovered", Timeout: 3 * time.Second})
	if err != nil || res.Output != "recovered" {
		t.Fatalf("foreground job was not stopped safely: %+v %v", res, err)
	}
}

func TestProtectedPaneCannotAlterHostRuntimeState(t *testing.T) {
	ctx := context.Background()
	c, err := tmux.NewClient("", fmt.Sprintf("taimux-runtime-state-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.KillAll(ctx) })
	work := t.TempDir()
	if _, err = c.Start(ctx, tmux.StartOptions{Name: "dev", WorkDir: work, Command: []string{"/bin/sh"}, SandboxPolicy: sandbox.Policy{Enabled: true, Driver: "auto", WritablePaths: []string{work, "/tmp"}}}); err != nil {
		t.Fatal(err)
	}
	s := New(c)
	owner, err := s.Controller(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := runtimeDir(c.Socket, owner.SessionID)
	marker := filepath.Join(dir, "fixture.txt")
	if err = os.WriteFile(marker, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "printf corrupt > " + quote(marker), Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 {
		t.Fatalf("protected pane changed host state: %+v", res)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "preserve" {
		t.Fatalf("host fixture changed: %q %v", data, err)
	}
}

func TestControllerRestartPreservesSpoolWithoutReplay(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "printf first; sleep 0.5; printf second"})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.Controller(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if err = syscall.Kill(owner.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	// Poll until a new controller takes over after SIGKILL.
	var restarted *ControllerInfo
	restartDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(restartDeadline) {
		c, cErr := s.Controller(ctx, "dev")
		if cErr == nil && c.PID != owner.PID {
			restarted = c
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if restarted == nil {
		t.Fatal("controller did not restart")
	}
	state, err := s.Status(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.State != "interrupted" && state.State != "completed" {
		t.Fatalf("uncertain job state: %+v", state)
	}
	var page *JobOutput
	outDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(outDeadline) {
		page, err = s.Output(ctx, job.ID, OutputOptions{})
		if err == nil && page.Text == "firstsecond" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	if page == nil || page.Text != "firstsecond" {
		t.Fatalf("collector did not survive controller restart: %+v", page)
	}
}

func TestUnsupportedShellDoesNotReceiveWrapper(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	if err := s.Kill(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, tmux.StartOptions{Name: "dev", Command: []string{"/bin/cat"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "echo SHOULD_NOT_APPEAR"}); err == nil {
		t.Fatal("TUI accepted shell execution")
	}
	snap, err := s.Capture(ctx, tmux.CaptureOptions{Session: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(snap.Text, "SHOULD_NOT_APPEAR") || strings.Contains(snap.Text, "wrapper") {
		t.Fatalf("wrapper was injected into TUI: %s", snap.Text)
	}
}

func TestZshAdapterAndSessionNameReuse(t *testing.T) {
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Skip("zsh not installed")
	}
	t.Setenv("ZDOTDIR", t.TempDir())
	s := testService(t)
	ctx := context.Background()
	_ = s.Kill(ctx, "dev")
	if _, err := s.Start(ctx, tmux.StartOptions{Name: "dev", Command: []string{"/bin/zsh"}}); err != nil {
		t.Fatal(err)
	}
	first, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "export ZSH_JOB_VALUE=ok; cd /tmp; printf '%s' $ZSH_JOB_VALUE", Timeout: 3 * time.Second})
	if err != nil || first.Output != "ok" {
		t.Fatalf("zsh stateful exec: %+v %v", first, err)
	}
	if err = s.Kill(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Start(ctx, tmux.StartOptions{Name: "dev", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	second, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "sleep 3; printf new"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Cancel(ctx, first.JobID); err != nil {
		t.Fatal(err)
	}
	state, err := s.Status(ctx, second.ID)
	if err != nil || state.State != "running" {
		t.Fatalf("old job cancellation redirected to reused name: %+v %v", state, err)
	}
	old, err := s.Status(ctx, first.JobID)
	if err != nil || old.State != "completed" {
		t.Fatalf("old result lost: %+v %v", old, err)
	}
}

func TestExecReplacementLosesManagedShellLease(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "exec /bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	job, err = s.WaitJob(ctx, job.ID, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "interrupted" || job.ExitCode != nil {
		t.Fatalf("exec replacement became false completion: %+v", job)
	}
	if _, err = s.Submit(ctx, SubmitOptions{Session: "dev", Command: "printf must_not_queue"}); err == nil {
		t.Fatal("new command entered a replaced shell")
	}
	if _, err = s.Cancel(ctx, job.ID); err == nil {
		t.Fatal("replacement shell was mistaken for the original shell after cancellation")
	}
}

func TestLegacyControllerKeepsUnverifiedProtection(t *testing.T) {
	ctx := context.Background()
	namespace := fmt.Sprintf("taimux-legacy-runtime-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", namespace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.KillAll(ctx) })
	command := exec.Command(c.Binary, "-L", namespace, "-f", "/dev/null", "new-session", "-d", "-s", "dev", "-e", "HISTFILE=/dev/null", "/bin/sh")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("legacy fixture: %v %s", err, output)
	}
	s := New(c)
	info, err := s.Session(ctx, "dev")
	if err != nil || info.Protection != "legacy_unverified" {
		t.Fatalf("legacy protection changed: %+v %v", info, err)
	}
	res, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "printf legacy", Timeout: 3 * time.Second})
	if err != nil || res.Output != "legacy" {
		t.Fatalf("legacy controller: %+v %v", res, err)
	}
	bound, err := c.Bind(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Kill(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Start(ctx, tmux.StartOptions{Name: "dev", Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	text := "MUST_NOT_REDIRECT"
	if err = bound.Inject(ctx, tmux.SendOptions{Session: "dev", Text: &text}); err == nil {
		t.Fatal("legacy binding redirected to a replacement session")
	}
}

func TestJobStorageFailureBeforeDispatch(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	owner, err := s.Controller(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := runtimeDir(s.Client.Socket, owner.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	jobs := filepath.Join(dir, "jobs")
	if err = os.Rename(jobs, jobs+".saved"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(jobs, []byte("fixture blocks metadata writes"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(jobs); _ = os.Rename(jobs+".saved", jobs) })
	_, err = s.Submit(ctx, SubmitOptions{Session: "dev", Command: "echo SHOULD_NOT_RUN"})
	var appErr *Error
	if !errors.As(err, &appErr) || appErr.Code != "storage_failure" {
		t.Fatalf("storage error hidden: %v", err)
	}
	snap, err := s.Capture(ctx, tmux.CaptureOptions{Session: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(snap.Text, "SHOULD_NOT_RUN") {
		t.Fatal("command ran despite acceptance storage failure")
	}
}

func TestAtomicInputAndValidationBeforeSideEffects(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	_ = s.Kill(ctx, "dev")
	work := t.TempDir()
	input := filepath.Join(work, "input")
	if _, err := s.Start(ctx, tmux.StartOptions{Name: "dev", WorkDir: work, Command: []string{"/bin/sh", "-c", "stty -echo; cat > input"}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			_, err := s.Send(ctx, tmux.SendOptions{Session: "dev", Keys: []string{"A", "B", "C"}, Enter: true})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	deadline := time.Now().Add(time.Second)
	var data []byte
	for time.Now().Before(deadline) {
		data, _ = os.ReadFile(input)
		if strings.Count(string(data), "\n") == 8 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if string(data) != strings.Repeat("ABC\n", 8) {
		t.Fatalf("input actions interleaved: %q", data)
	}
	for _, expression := range []string{"[", "("} {
		if _, err := s.Send(ctx, tmux.SendOptions{Session: "dev", Keys: []string{"MUST_NOT_SEND"}, Enter: true, WaitFor: expression}); err == nil {
			t.Fatal("invalid regex accepted")
		}
	}
	literal := "Enter C-c -X hé界🙂\nline two\n"
	if _, err := s.Send(ctx, tmux.SendOptions{Session: "dev", Text: &literal}); err != nil {
		t.Fatal(err)
	}
	wantInput := strings.Repeat("ABC\n", 8) + literal
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		data, _ = os.ReadFile(input)
		if string(data) == wantInput {
			break
		}
	}
	if string(data) != wantInput {
		t.Fatalf("literal text changed or invalid action injected: %q", data)
	}
	events, err := s.Events(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, event := range events {
		counts[event.Type]++
	}
	if counts["start"] != 1 || counts["send"] != 9 {
		t.Fatalf("lifecycle hooks duplicated or missing: %+v", counts)
	}
}

func TestUnresponsiveCancellationAndShellDeath(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "trap '' INT; printf TRAP_READY; sleep 6"})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		page, _ := s.Output(ctx, job.ID, OutputOptions{})
		if page != nil && strings.Contains(page.Text, "TRAP_READY") {
			break
		}
	}
	running, err := s.Cancel(ctx, job.ID)
	var appErr *Error
	if !errors.As(err, &appErr) || appErr.Code != "cancellation_failed" || running.State != "running" {
		t.Fatalf("unresponsive cancellation misreported: %+v %v", running, err)
	}
	job, err = s.WaitJob(ctx, job.ID, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "completed" {
		t.Fatalf("late natural completion mislabeled: %+v", job)
	}
	job, err = s.Submit(ctx, SubmitOptions{Session: "dev", Command: "exit"})
	if err != nil {
		t.Fatal(err)
	}
	job, err = s.WaitJob(ctx, job.ID, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "interrupted" || job.ExitCode != nil {
		t.Fatalf("shell death became false success: %+v", job)
	}
}

func TestOutputWriteFailureIsExplicit(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	owner, err := s.Controller(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := runtimeDir(s.Client.Socket, owner.SessionID)
	data, err := os.ReadFile(filepath.Join(dir, "collector.json"))
	if err != nil {
		t.Fatal(err)
	}
	var collector ControllerInfo
	if err = json.Unmarshal(data, &collector); err != nil {
		t.Fatal(err)
	}
	if err = syscall.Kill(collector.PID, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(collector.PID, syscall.SIGCONT) })
	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "printf output"})
	if err != nil {
		t.Fatal(err)
	}
	path, _ := jobPath(dir, job.ID, ".raw")
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err = syscall.Kill(collector.PID, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	job, err = s.WaitJob(ctx, job.ID, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "failed" || job.Reason != "storage_failure" || !job.OutputIncomplete {
		t.Fatalf("output write failure hidden: %+v", job)
	}
}

func TestUTF8AndControlSequencePagination(t *testing.T) {
	data := []byte("hé界🙂\033[31mred\033[0m\r\n")
	var result strings.Builder
	for len(data) > 0 {
		chunk, consumed, err := normalizeOutput(data, 4, true)
		if err != nil {
			t.Fatal(err)
		}
		if consumed == 0 {
			t.Fatal("normalization cursor stalled")
		}
		result.WriteString(chunk)
		data = data[consumed:]
	}
	if result.String() != "hé界🙂red\n" {
		t.Fatalf("UTF-8 normalization changed text: %q", result.String())
	}
	if text, _, err := normalizeOutput([]byte("a\r\r\nb\rc"), 64, true); err != nil || text != "a\nbc" {
		t.Fatalf("standalone carriage return became an extra line: %q %v", text, err)
	}
	if _, _, err := normalizeOutput([]byte("\x1b]"+strings.Repeat("x", 8192)), 4, false); err == nil {
		t.Fatal("oversized control sequence silently stalled the continuation cursor")
	}
}

func TestScreenshotCropCannotBypassSourceBudget(t *testing.T) {
	if err := ValidateScreenshot("0,0,1,1", 1, 14, 4096, 4096, false); err == nil {
		t.Fatal("tiny crop bypassed the source raster allocation budget")
	}
}

func TestCaptureStatusAndKillDuringExecObservation(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	done := make(chan *tmux.ExecResult, 1)
	go func() {
		result, _ := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "printf before; sleep 20", Timeout: 10 * time.Second})
		done <- result
	}()
	var id string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		events, _ := s.Events(ctx, "dev")
		for _, event := range events {
			if event.Type == "submit" {
				id = event.JobID
			}
		}
		if id != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("exec was not accepted")
	}
	start := time.Now()
	if _, err := s.Capture(ctx, tmux.CaptureOptions{Session: "dev"}); err != nil {
		t.Fatal(err)
	}
	job, err := s.Status(ctx, id)
	if err != nil || job.State != "running" {
		t.Fatalf("status blocked or lost active job: %+v %v", job, err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("read-only operations blocked behind the job (took %s)", elapsed)
	}
	if err = s.Kill(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if result == nil || result.ExitCode != -1 || result.State != "interrupted" {
			t.Fatalf("kill did not reach exec observer as terminal state: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("kill waited for exec observer deadline")
	}
}
func TestDurableJobsStateOutputAndTimeout(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	for _, command := range []string{"export JOB_VAR=retained; cd /tmp; pwd", "printf '%s' \"$JOB_VAR\""} {
		res, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: command, Timeout: 3 * time.Second})
		if err != nil {
			t.Fatalf("stateful exec %q: %v (%+v)", command, err, res)
		}
		if res.ExitCode != 0 || res.JobID == "" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if strings.Contains(command, "JOB_VAR\"") && res.Output != "retained" {
			t.Fatalf("state lost: %+v", res)
		}
	}
	gate := filepath.Join(t.TempDir(), "release-job")
	gatedCmd := fmt.Sprintf("printf before; while [ ! -f %q ]; do sleep 0.05; done; printf after", gate)
	res, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: gatedCmd, Timeout: 100 * time.Millisecond})
	if !errors.Is(err, tmux.ErrExecTimeout) || res == nil || res.JobID == "" || res.ExitCode != -1 {
		t.Fatalf("unexpected timeout: %+v %v", res, err)
	}
	if _, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "echo must_not_queue"}); err == nil {
		t.Fatal("overlapping job accepted")
	}
	if err := os.WriteFile(gate, []byte("go"), 0600); err != nil {
		t.Fatal(err)
	}
	job, err := s.WaitJob(ctx, res.JobID, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "completed" || job.ExitCode == nil || *job.ExitCode != 0 {
		t.Fatalf("timed-out job did not finish: %+v", job)
	}
	page, err := s.Output(ctx, job.ID, OutputOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Text != "beforeafter" {
		t.Fatalf("output was not retained: %+v", page)
	}
	if err = s.Kill(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	job, err = s.Status(ctx, job.ID)
	if err != nil || job.State != "completed" {
		t.Fatalf("completed result lost on session death: %+v %v", job, err)
	}
}

func TestStartupShellInitBeforeExec(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("bash not installed")
	}
	rcPath := filepath.Join(t.TempDir(), "bashrc")
	if err := os.WriteFile(rcPath, []byte("/bin/sleep 0.25\nexport STARTUP_RC_DONE=ready\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := testService(t)
	ctx := context.Background()
	if err := s.Kill(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, tmux.StartOptions{Name: "dev", Command: []string{"/bin/bash", "--rcfile", rcPath}}); err != nil {
		t.Fatal(err)
	}
	res, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "printf '%s' \"$STARTUP_RC_DONE\"", Timeout: 5 * time.Second})
	if err != nil || res.Output != "ready" {
		t.Fatalf("exec during shell rc initialization failed: %+v %v", res, err)
	}
}

func TestExecKillOnTimeoutVerifiedAndUnresponsive(t *testing.T) {
	s := testService(t)
	ctx := context.Background()

	// 1. Responsive command cancelled on timeout updates state and releases pane.
	res, err := s.Exec(ctx, tmux.ExecOptions{
		Session:       "dev",
		Command:       "printf partial; sleep 30",
		Timeout:       120 * time.Millisecond,
		KillOnTimeout: true,
	})
	if !errors.Is(err, tmux.ErrExecTimeout) || res == nil || !res.TimedOut || res.JobID == "" {
		t.Fatalf("unexpected kill_on_timeout result: %+v %v", res, err)
	}
	if res.State != "cancelled" {
		t.Fatalf("expected cancelled state after kill_on_timeout, got %+v", res)
	}
	next, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "printf after_cancel", Timeout: 3 * time.Second})
	if err != nil || next.Output != "after_cancel" {
		t.Fatalf("pane did not recover after kill_on_timeout: %+v %v", next, err)
	}

	// 2. SIGINT-ignoring command surfaces cancellation_failed without killing session.
	unresponsive, err := s.Exec(ctx, tmux.ExecOptions{
		Session:       "dev",
		Command:       "trap '' INT; sleep 6",
		Timeout:       400 * time.Millisecond,
		KillOnTimeout: true,
	})
	var appErr *Error
	if !errors.Is(err, tmux.ErrExecTimeout) || !errors.As(err, &appErr) || appErr.Code != "cancellation_failed" {
		t.Fatalf("expected timeout wrapping cancellation_failed, got res=%+v err=%v", unresponsive, err)
	}
	if unresponsive == nil || unresponsive.State != "running" || unresponsive.Reason != "cancellation_failed" {
		t.Fatalf("unexpected unresponsive kill_on_timeout result: %+v", unresponsive)
	}
	finished, err := s.WaitJob(ctx, unresponsive.JobID, 10*time.Second)
	if err != nil || finished.State != "completed" {
		t.Fatalf("session was killed or job did not finish naturally: %+v %v", finished, err)
	}
}

func TestStatusWithExpiredContextDoesNotMarkSessionEnded(t *testing.T) {
	s := testService(t)
	ctx := context.Background()

	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "sleep 1"})
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}

	expiredCtx, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	if st, err := s.Status(expiredCtx, job.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded for expired Status context, got st=%+v err=%v", st, err)
	}

	// The live job must NOT have been corrupted to interrupted/session_ended.
	live, err := s.Status(ctx, job.ID)
	if err != nil {
		t.Fatalf("follow-up Status failed: %v", err)
	}
	if live.State == "interrupted" && live.Reason == "session_ended" {
		t.Fatalf("expired Status context corrupted live job to session_ended: %+v", live)
	}
	finished, err := s.WaitJob(ctx, job.ID, 4*time.Second)
	if err != nil || finished.State != "completed" {
		t.Fatalf("expected job to complete normally, got %+v %v", finished, err)
	}
}

func TestCompoundExecReplacementAndSafeExecForms(t *testing.T) {
	if commandReplacesShell("(exec /bin/sh)") || commandReplacesShell("exec 3>&1; echo hi >&3") || commandReplacesShell("echo 'exec /bin/sh'") {
		t.Fatal("safe exec form misclassified as shell replacement")
	}
	if !commandReplacesShell("exec /bin/sh") || !commandReplacesShell("printf before; exec /bin/sh") || !commandReplacesShell("cd /tmp && exec 2>/dev/null /bin/sh") {
		t.Fatal("shell replacement command was not detected")
	}

	s := testService(t)
	ctx := context.Background()

	// Redirection-only exec and subshell exec complete normally.
	res, err := s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "exec 3>&1; printf fd3 >&3; exec 3>&-", Timeout: 3 * time.Second})
	if err != nil || res.ExitCode != 0 || res.Output != "fd3" {
		t.Fatalf("redirection-only exec failed: %+v %v", res, err)
	}
	res, err = s.Exec(ctx, tmux.ExecOptions{Session: "dev", Command: "(exec /bin/echo subshell)", Timeout: 3 * time.Second})
	if err != nil || res.ExitCode != 0 || res.Output != "subshell" {
		t.Fatalf("subshell exec failed: %+v %v", res, err)
	}

	// Compound shell replacement transitions to interrupted/shell_replaced and clears active lock.
	job, err := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "printf before; exec /bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	job, err = s.WaitJob(ctx, job.ID, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "interrupted" || job.Reason != "shell_replaced" || job.ExitCode != nil || job.FinishedAt == nil {
		t.Fatalf("compound exec replacement misclassified: %+v", job)
	}
	_, submitErr := s.Submit(ctx, SubmitOptions{Session: "dev", Command: "printf must_not_run"})
	var appErr *Error
	if !errors.As(submitErr, &appErr) || appErr.Code != "shell_replaced" {
		t.Fatalf("expected shell_replaced on follow-up submit, got %v", submitErr)
	}
}
