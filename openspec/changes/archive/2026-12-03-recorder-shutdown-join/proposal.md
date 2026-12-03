# Proposal

## Why

The background flight-recorder sampler (`internal/recorder/sampler.go`) has two lifecycle bugs at opposite ends of its lifetime:
1. On **startup**, production spawns `taimux __record-daemon` without detaching it into its own OS session (`Setsid: true`), so process-group-reaping callers (such as AI agent tool runners) silently kill the sampler the moment `taimux start --record` exits — causing replays to miss intermediate and trailing viewport frames until the next explicit command.
2. On **shutdown**, neither the in-process `go test` goroutine (`context.Background()`) nor the production `__record-daemon` process is tracked or joined when a session is killed or rolled back — causing `TestCLIWaitStylesScrollbackRegionScaleAndScreenshotPath` in `cmd/taimux/main_test.go` to fail on `TempDir RemoveAll cleanup: directory not empty` (`REVIEW.md` finding `F7`) and risking spurious recording errors on rapid start/stop cycles.

## What Changes

- Detach spawned `taimux __record-daemon` child processes into their own OS session (`Setsid: true`) so the background differential sampler survives after `taimux start --record` exits under process-group-reaping callers.
- Track spawned background samplers by run directory / session identity so session termination (`Kill`, `KillAll`, `EmergencyKill`) and startup rollback stop and join any active sampler before returning.
- Cancel and await in-process test samplers (via `context.CancelFunc` + `sync.WaitGroup`) and terminate/join detached `__record-daemon` samplers (via tracked PID / stop signal) with a bounded shutdown timeout so no writes occur to the recording run directory after teardown completes.
- Ensure `initSessionRecording` rollback in `internal/app/recording.go` stops any started sampler before cleaning up partial run directories.
- Add deterministic regression tests verifying both detached sampler survival across `start` exit and clean shutdown join on `kill` / rollback (including `TestCLIWaitStylesScrollbackRegionScaleAndScreenshotPath`).

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-recording`: Modify "Recoverable event and frame publication" to require that stopping or rolling back a recorded session stops and joins its background sampler so no in-flight frame or exit commits write to the run directory after shutdown returns.

## Impact

- `internal/recorder/sampler.go`: Sampler lifecycle tracking, cancellation, and wait/join helpers.
- `internal/app/recording.go` and `internal/app/service.go`: Persist sampler PID/handle in recording binding (or registry) and stop/join the sampler on session `Kill`, `KillAll`, `EmergencyKill`, and `initSessionRecording` rollback.
- `cmd/taimux/main_test.go` / `cmd/taimux/recording_test.go`: Regression tests and green `go test ./...` teardown.
