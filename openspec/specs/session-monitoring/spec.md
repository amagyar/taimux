# session-monitoring Specification

## Purpose

Provides a unified, host-owned live terminal monitoring board (`taimux top`) for discovering, previewing, inspecting, watching, attaching to, and emergency-terminating active `taimux` sessions across namespaces from a single read-only-by-default interface.

## Requirements

### Requirement: Unified session monitoring command and namespace discovery
The system SHALL provide a `taimux top` command (with `monitor` as an alias) that launches a live interactive terminal monitoring board. When `--socket` is not explicitly provided, the monitor SHALL discover and display sessions across all owner-verified local `taimux` namespaces. When `--socket <name>` is explicitly provided, the monitor SHALL scope discovery and display to that namespace.

#### Scenario: Launching `taimux top` across multiple namespaces
- **WHEN** active sessions exist in both the default `taimux` namespace and a custom `project-b` namespace and a user runs `taimux top` without `--socket`
- **THEN** the monitor displays sessions from both namespaces with namespace labels distinguishing them

#### Scenario: Launching `taimux top` with a single active namespace
- **WHEN** active sessions exist only in the default `taimux` namespace and a user runs `taimux top`
- **THEN** the monitor displays all sessions in that namespace without redundant namespace clutter

#### Scenario: Filtering to a single namespace with explicit `--socket`
- **WHEN** sessions exist in `taimux` and `project-b` and a user runs `taimux --socket project-b top`
- **THEN** the monitor displays only sessions belonging to `project-b`

#### Scenario: Running `taimux top` without an interactive terminal
- **WHEN** a user invokes `taimux top` with non-TTY standard input or output
- **THEN** the command fails immediately with an actionable error instead of corrupting terminal output

#### Scenario: Empty session state remains live
- **WHEN** a user runs `taimux top` while no sessions are active
- **THEN** the monitor displays an empty-state view and automatically populates sessions as they start without requiring a restart

### Requirement: Live session metadata, badges, and durable job visibility
The monitor SHALL display each discovered session's name, namespace when multiple namespaces are active, live state (`running` or `exited` with exit status when retained via `--keep`), protection and containment badge (`FULL`, `SANDBOXED`, `UNRESTRICTED`, or `LEGACY`), active durable job indicator, and active read-only watcher count, refreshing periodically without blocking agent mutations.

#### Scenario: Distinguishing protection and containment tiers
- **WHEN** full-contained, native sandboxed, unrestricted, and legacy sessions are running concurrently
- **THEN** the session list renders distinct `FULL`, `SANDBOXED`, `UNRESTRICTED`, and `LEGACY` badges accurately reflecting each session's registry metadata

#### Scenario: Displaying active durable job and watcher counts
- **WHEN** a session has a running durable job and an attached read-only watcher
- **THEN** the monitor displays the active job identifier/status and the non-zero watcher count in the session list and detail header

#### Scenario: Polling remains non-blocking and resilient to transient session exits
- **WHEN** a session exits or is killed externally between refresh ticks
- **THEN** the monitor updates the session list cleanly on the next refresh without crashing or losing selection stability

### Requirement: Safe live ANSI terminal preview with zoom and viewport handling
The monitor SHALL render a live 2D ANSI cell preview of the currently selected session's viewport, preserving SGR colors, text attributes, and wide-character alignment for both shell output and full-screen TUI tools without resizing the session's locked manual viewport. The monitor SHALL sanitize preview rendering through a parsed cell grid so untrusted terminal escape sequences cannot affect the host terminal.

#### Scenario: Rendering a full-screen TUI session in the preview pane
- **WHEN** the selected session is running a full-screen TUI application (such as `opencode`) inside a locked `120x36` viewport
- **THEN** the preview pane renders the live styled screen cells and updates on refresh ticks while the session's manual viewport dimensions remain unchanged

#### Scenario: Clipping indicator, zoom, and pan on smaller host terminals
- **WHEN** the preview pane is smaller than the selected session's locked viewport dimensions
- **THEN** the monitor crops the preview cleanly, indicates the visible region versus full viewport size, and allows toggling preview zoom (`z`) or panning the clipped region

#### Scenario: Blocking untrusted escape sequences from session output
- **WHEN** a monitored session outputs OSC 52 clipboard writes, OSC 8 hyperlinks, window-title sequences, or raw cursor escapes
- **THEN** the monitor strips or neutralizes them during cell-grid rendering and emits only safe SGR attributes to the host terminal

### Requirement: Collapsible best-available session events drawer
The monitor SHALL provide a collapsible events drawer (`e`) for the selected session. When recording is enabled for the selected session, the drawer SHALL display recent recording events (`events.jsonl`) with a recording indicator; otherwise, it SHALL fall back to recent controller lifecycle events (`actions.jsonl`).

#### Scenario: Viewing recording events for a recorded session
- **WHEN** the operator opens the events drawer for a session started with `--record`
- **THEN** the drawer shows recent chronological recording entries (including timestamp, event type, summary, and exit code/duration when present) and indicates active recording

#### Scenario: Falling back to lifecycle events for an unrecorded session
- **WHEN** the operator opens the events drawer for a session without recording enabled
- **THEN** the drawer displays recent controller lifecycle events (such as `start`, `exec`, `send`, and job transitions) from the session's action log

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

### Requirement: Host-owned emergency termination using immutable session identity
The monitor SHALL allow the operator to initiate emergency termination (`Ctrl+K`) for the selected session via an explicit confirmation prompt. Confirmed termination SHALL invoke host-owned teardown bound to the selected session's immutable session identity and namespace, refusing to terminate a replacement session that reused the same name.

#### Scenario: Confirming emergency termination from the monitor
- **WHEN** the operator presses `Ctrl+K` on a selected session and confirms the prompt
- **THEN** the monitor terminates that exact session (including its backend cleanup scope) via host-owned control, reports success or failure in the status bar, and refreshes the session list

#### Scenario: Canceling emergency termination
- **WHEN** the operator presses `Ctrl+K` and cancels or dismisses the confirmation prompt
- **THEN** no termination occurs and the session continues running undisturbed

#### Scenario: Preventing recycled-name termination race
- **WHEN** a selected session exits and a new session is created with the same name before the operator confirms `Ctrl+K`
- **THEN** termination targets the original immutable session identity and refuses to kill the newer replacement session

### Requirement: Read-only oversight boundary and watcher-gate preservation
The monitor SHALL operate strictly on the host side as a read-only observer by default, SHALL NOT execute helpers inside confined sessions, and SHALL NOT count as an attached read-only watcher for `--require-watcher` enforcement until the operator explicitly enters `attach -w`.

#### Scenario: Passively viewing a watcher-gated session does not unlock execution
- **WHEN** a session is started with `--require-watcher` and is visible and previewed in `taimux top` with no `attach -w` client connected
- **THEN** `exec`, `send`, and `job_submit` calls against that session continue to fail with `no_watcher`

#### Scenario: Entering watch mode from the board satisfies `--require-watcher`
- **WHEN** the operator presses `Enter` or `w` on a `--require-watcher` session in `taimux top`
- **THEN** the resulting `attach -w` client increments the session's watcher count and permits watcher-gated execution while attached
