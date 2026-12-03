# Design

## Context

See `proposal.md` for motivation (`REVIEW.md` finding `F7`). In `internal/recorder/sampler.go`, `SpawnBackgroundSamplerForRun` has two execution modes:
- Under `go test` (`strings.HasSuffix(exe, ".test")`), it starts a fire-and-forget goroutine with `context.Background()` and returns `nil`.
- In production binaries, it starts a detached `taimux __record-daemon` child process and waits on it in an unjoined goroutine.

Neither mode records a cancellation handle or PID in `recordingBinding` (`internal/app/recording.go`), so `Service.Kill`, `Service.KillAll`, `Service.EmergencyKill`, and `initSessionRecording` rollback cannot stop or join the sampler before returning or cleaning up directories.

## Goals / Non-Goals

**Goals:**
- Guarantee that no in-process sampler goroutine or spawned `__record-daemon` process writes to a run directory after session termination or startup rollback returns.
- Keep `RunSampler` cancellation-safe so an in-flight `RecordSnapshot` / `RecordExitIfNeeded` finishes cleanly rather than leaving a torn write.
- Preserve detached daemon operation when a recorded session outlives the CLI `start` command.

**Non-Goals:**
- Changing the on-disk recording format (`events.jsonl`, `frames/`, `meta.json`).
- Rewriting `__record-daemon` into a long-lived multi-session daemon.

## Decisions

1. **In-process sampler registry keyed by run directory (`internal/recorder/sampler.go`)**
   - Maintain a mutex-protected map of active in-process samplers (`runDir -> {cancel, done}`) with a `StopSampler(ctx, runDir)` helper that cancels the sampler's context and waits on `done` (or `ctx.Done()`).
   - *Rationale:* In `go test`, `start` and `kill` run in the same process; canceling the context and waiting on `done` guarantees deterministic join before `t.TempDir()` cleanup runs.
   - *Alternative considered:* Polling `events.jsonl` in tests. Rejected because it hides the real lifecycle leak instead of fixing it.

2. **Detach and track `__record-daemon` PID in `recordingBinding` (`internal/recorder/sampler.go`, `internal/app/recording.go`)**
   - Set `cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}` when spawning `taimux __record-daemon` so the sampler does not share the invoking `taimux start` process group and is not killed when a parent harness reaps the command's process group.
   - Return the spawned sampler PID (0 for in-process test samplers) from `StartBackgroundSamplerForRun` (keeping `SpawnBackgroundSamplerForRun` compatible) and persist `SamplerPID` in `recording.json`.
   - On `Kill` / `KillAll` / `EmergencyKill` and startup rollback, call `recorder.StopSampler(ctx, recDir, samplerPID)`: first stop/join any in-process sampler for `recDir`; if `samplerPID > 0`, send `SIGTERM` and wait briefly (bounded timeout) for exit so the daemon finishes any in-flight commit and does not write after kill returns.
   - *Rationale:* Fixes both halves of the daemon lifecycle: reliable survival after `taimux start --record` exits, and deterministic stop/join on `kill` or rollback.

3. **Run `StopSampler` before `CleanupPartialRun` on rollback**
   - In `initSessionRecording`, ensure rollback stops/joins any started sampler before calling `recorder.CleanupPartialRun`.

## Risks / Trade-offs

- [Risk] `SIGTERM` to a recycled PID if a stale `recording.json` outlives the daemon → Mitigation: verify process identity/command (`__record-daemon`) or only signal when the binding belongs to the session being killed and the PID is still alive in the same session lifecycle.
- [Risk] Bounded wait during `EmergencyKill` could delay emergency detach if the sampler is stuck in `tmux capture-pane` → Mitigation: kill the tmux session first (which unblocks `capture-pane` immediately), then stop/join the sampler with a short timeout (e.g. 2s).
