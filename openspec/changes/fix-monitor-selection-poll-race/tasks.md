# Tasks

## 1. Selection Preservation in UIState

- [x] 1.1 Update `UIState.ApplySnapshot` in `internal/monitor/tui.go` to preserve `u.Selected` whenever the selected session still exists in `snap.Sessions`, falling back to `snap.SelectedKey` or the first session only when absent; verify with `TestUIStateApplySnapshotPreservesUserSelectionAgainstStalePoll` in `internal/monitor/tui_test.go`.

## 2. Poll Generation Tracking and Refresh Coalescing in Run Loop

- [x] 2.1 Update `Run` in `internal/monitor/tui.go` to tag background polls with a monotonic `pollGen`, cancel and discard stale in-flight polls on `ActionRefresh` / `ActionWatch` / `ActionAttach` / `ActionKill`, and coalesce pending refreshes via `pollPending` so a fresh poll immediately runs for the latest selection; verify with `TestRunMouseClickDuringInFlightPollDoesNotRevertSelection` in `internal/monitor/tui_test.go`.
- [x] 2.2 Run `go test -race -v -run 'TestUIState|TestRun|TestCollector|TestParseInput|TestRenderPreview' ./internal/monitor/...` and `go build ./...` to confirm all monitor unit/PTY tests pass race-free and all packages compile.
