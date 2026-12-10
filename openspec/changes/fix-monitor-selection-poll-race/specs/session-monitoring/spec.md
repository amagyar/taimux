## MODIFIED Requirements

### Requirement: Keyboard and SGR mouse navigation with watch and interactive attach handoff
The monitor SHALL support keyboard and SGR mouse navigation (click to select/focus, double-click to watch, wheel to scroll). User-initiated selection changes SHALL NOT be reverted by stale in-flight background polls and SHALL trigger a fresh refresh. Selecting watch (`Enter`, `w`, or double-click) SHALL suspend the TUI and hand off to read-only `taimux attach -w`, while `a` SHALL hand off to interactive `taimux attach`. On detach, the monitor SHALL resume cleanly and refresh state.

#### Scenario: Dropping into read-only watch mode and returning to the board
- **WHEN** the operator selects a session and presses `Enter` or `w`
- **THEN** the monitor restores terminal state, attaches in read-only watch mode (`attach -w`) with the watch HUD and `Ctrl+K` kill switch, and resumes `taimux top` after the operator detaches with `C-b d`

#### Scenario: Escalating to interactive attach and returning to the board
- **WHEN** the operator selects a session and presses `a`
- **THEN** the monitor hands off to interactive `taimux attach` for that session and resumes `taimux top` after the operator detaches

#### Scenario: Selecting and scrolling with the mouse
- **WHEN** the operator clicks a session row or scrolls the mouse wheel over the session list, events drawer, or clipped preview
- **THEN** the monitor updates the active selection or scroll offset accordingly without sending any input to the monitored session

#### Scenario: Selecting a session while a background refresh poll is in flight
- **WHEN** a periodic background refresh poll is running for the previously selected session and the operator clicks or navigates to a different session before that poll completes
- **THEN** the monitor keeps the operator's newly selected session active, discards the stale poll result, and immediately runs a fresh poll to update the preview and metadata for the newly selected session
