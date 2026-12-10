# Design

## Context

See `proposal.md` for motivation. In `internal/monitor/tui.go`, `Run` drives a single event loop that reads keyboard/mouse input, runs a 500ms ticker, and delegates `Collector.Collect` to a single background goroutine guarded by `polling bool`. Previously, `refreshReq` was dropped while `polling` was true, and `UIState.ApplySnapshot` unconditionally overwrote `u.Selected` with `snap.SelectedKey`.

## Goals / Non-Goals

**Goals:**
- Prevent stale background snapshots from reverting `ui.Selected` or overwriting fresh post-attach/post-kill state.
- Ensure user-triggered refreshes (`ActionRefresh`) are never lost when a poll is already in flight, while keeping at most one background poll running at a time.
- Cancel obsolete in-flight polls promptly so fresh preview captures start without waiting for slow namespaces.

**Non-Goals:**
- Changing the `Collector.Collect` concurrency model or adding background caching of previews for unselected sessions.
- Changing SGR mouse parsing or keybinding behavior.

## Decisions

1. **Monotonic poll generation (`pollGen`) + single in-flight poll with `pollPending` coalescing**
   - Each background poll captures `gen := pollGen` and sends `pollResult{gen, snap}` on `snapCh`.
   - `requestFreshPoll` increments `pollGen`; if a poll is in flight, it sets `pollPending = true` and cancels `pollCancel` so the stale poll finishes quickly and immediately triggers a single follow-up poll with the latest `ui.Selected` and `ui.EventsOpen`.
   - When `res := <-snapCh` arrives, `ApplySnapshot` and `draw` only run if `res.gen == pollGen`.
   - `ActionWatch`, `ActionAttach`, and `ActionKill` call `invalidateInFlightPoll()` (`pollGen++`, `pollPending = false`, `pollCancel()`) before performing their synchronous post-action refresh so any pre-action poll result is discarded.
   - *Alternative considered*: Spawning a new poll goroutine immediately on every input without waiting for the previous one. Rejected because rapid clicking or key-repeat could spawn unbounded concurrent `tmux` subprocesses.

2. **Defense-in-depth in `UIState.ApplySnapshot`**
   - If `u.Selected` is non-empty and still present in `snap.Sessions`, `ApplySnapshot` keeps `u.Selected` rather than overwriting it with a mismatched `snap.SelectedKey`.
   - If `u.Selected` is empty or no longer present in `snap.Sessions`, it falls back to `snap.SelectedKey` (or `snap.Sessions[0]`), preserving existing exit-handling behavior.

## Risks / Trade-offs

- **Brief preview lag during rapid selection switches** → Because at most one poll runs at a time, switching sessions while a poll is in flight waits for the canceled poll goroutine to return before starting the new poll. Canceling `pollCtx` minimizes this window, and `pollPending` guarantees the latest selection is fetched immediately afterward instead of waiting for the next 500ms tick.
