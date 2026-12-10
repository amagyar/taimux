# Proposal

## Why

In `taimux top`, clicking or navigating to a different session while a periodic background refresh poll is in flight can intermittently snap the selection back to the previously selected session. This happens because the stale in-flight poll completes after the user's input and overwrites the active selection while the user's refresh request is dropped.

## What Changes

- Ensure user-initiated session selection changes in `taimux top` are never reverted by stale in-flight background polls.
- Track poll generations and coalesce pending refresh requests in the interactive monitor loop so an in-flight poll for an older selection is invalidated/canceled and immediately followed by a fresh poll for the newly selected session.
- Preserve the user's active selection in `UIState.ApplySnapshot` whenever that session is still present in the incoming snapshot.
- Add unit and PTY-based regression tests covering stale snapshot application and mouse selection during an in-flight background poll.

## Capabilities

### New Capabilities
- None.

### Modified Capabilities
- `session-monitoring`: Strengthen selection stability and refresh responsiveness under concurrent background polling during keyboard and mouse navigation.

## Impact

- `internal/monitor/tui.go`: Poll lifecycle management in `Run` and selection preservation in `UIState.ApplySnapshot`.
- `internal/monitor/tui_test.go`: Regression tests for stale snapshot preservation and clicking during an in-flight poll.
- No CLI flags, wire protocols, or external dependencies change.
