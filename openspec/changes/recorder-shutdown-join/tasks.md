# Tasks

## 1. Sampler Lifecycle Tracking and Join

- [ ] 1.1 Detach spawned `__record-daemon` processes with `SysProcAttr{Setsid: true}`, track in-process background samplers by run directory (`context.CancelFunc` + completion channel), expose `StopSampler(ctx, runDir, pid)` in `internal/recorder/sampler.go`, and return the spawned daemon PID from `StartBackgroundSamplerForRun` (keeping `SpawnBackgroundSamplerForRun` compatible); verify with unit tests in `internal/recorder/sampler_test.go` that `StopSampler` blocks until an in-flight `RecordSnapshot` completes and no writes occur after it returns, and that a spawned daemon runs in its own session (`SID == PID`).
- [ ] 1.2 Ensure `taimux __record-daemon` handles `SIGTERM` by canceling its sampler context and exiting cleanly after any in-flight commit finishes; verify with a unit/integration test that signaling a running sampler exits cleanly without corrupting `events.jsonl`.

## 2. Session Teardown and Rollback Integration

- [ ] 2.1 Persist the spawned sampler PID in `recordingBinding` (`internal/app/recording.go`) and invoke `recorder.StopSampler` during `Service.Kill`, `Service.KillAll`, `Service.EmergencyKill`, and `initSessionRecording` rollback (before `recorder.CleanupPartialRun`); verify with a test in `internal/app/` that rapid start/kill and rollback leave no late writes in the run directory.
- [ ] 2.2 Run `go test -count=3 ./cmd/taimux -run TestCLIWaitStylesScrollbackRegionScaleAndScreenshotPath` and full `go test ./...` to confirm the `TempDir RemoveAll cleanup: directory not empty` flake is resolved and all packages pass.
