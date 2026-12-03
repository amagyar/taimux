# Proposal

## Why

The background flight-recorder sampler (`internal/recorder/sampler.go`) is launched without lifecycle tracking or shutdown synchronization: under `go test` it runs as a fire-and-forget goroutine with `context.Background()`, and in production it runs as an untracked detached `__record-daemon` child process. When a recorded session is killed or rolled back, in-flight sampler commits continue writing to the run directory after shutdown returns — causing `TestCLIWaitStylesScrollbackRegionScaleAndScreenshotPath` in `cmd/taimux/main_test.go` to fail on `TempDir RemoveAll cleanup: directory not empty` (`REVIEW.md` finding `F7`) and risking spurious recording errors on rapid start/stop cycles.

## What Changes

- Track spawned background samplers by run directory / session identity so session termination (`Kill`, `KillAll`, `EmergencyKill`) and startup rollback stop and join any active sampler before returning.
- Cancel and await in-process test samplers (via `context.CancelFunc` + `sync.WaitGroup`) and terminate/join detached `__record-daemon` samplers (via tracked PID / stop signal) with a bounded shutdown timeout so no writes occur to the recording run directory after teardown completes.
- Ensure `initSessionRecording` rollback in `internal/app/recording.go` stops any started sampler before cleaning up partial run directories.
- Add deterministic regression tests verifying that no background sampler writes occur after session kill and that `TestCLIWaitStylesScrollbackRegionScaleAndScreenshotPath` passes cleanly.

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-recording`: Modify "Recoverable event and frame publication" to require that stopping or rolling back a recorded session stops and joins its background sampler so no in-flight frame or exit commits write to the run directory after shutdown returns.

## Impact

- `internal/recorder/sampler.go`: Sampler lifecycle tracking, cancellation, and wait/join helpers.
- `internal/app/recording.go` and `internal/app/service.go`: Persist sampler PID/handle in recording binding (or registry) and stop/join the sampler on session `Kill`, `KillAll`, `EmergencyKill`, and `initSessionRecording` rollback.
- `cmd/taimux/main_test.go` / `cmd/taimux/recording_test.go`: Regression tests and green `go test ./...` teardown.
