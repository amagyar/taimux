# Spec Delta

## ADDED Requirements

### Requirement: Dead-pane and ended-session visibility across interaction commands
The system SHALL detect when a session's pane has exited (`pane_dead`) or when a recorded session has ended (`session_exit`), expose `pane_dead` and `exit_code` in capture metadata, fail mutations immediately with `session_ended`, and abort waits without timing out on stale screens.

#### Scenario: Capturing a kept dead pane returns the final screen with exit metadata
- **WHEN** an agent runs `taimux capture app --format json` (without wait flags) on a `--keep` session whose process exited with code `1`
- **THEN** the command succeeds and returns the preserved final screen text with `pane_dead: true` and `exit_code: 1`

#### Scenario: Capturing a kept dead pane in text mode annotates exit status
- **WHEN** an agent runs `taimux capture app` (without wait flags) on a `--keep` session whose process exited with code `1`
- **THEN** the output includes the preserved final screen and clearly reports that the session ended with exit code `1`

#### Scenario: Sending input to a dead pane fails immediately with session_ended
- **WHEN** an agent runs `taimux send app "hello" --enter`, `taimux click app 1 1`, or `taimux scroll app 1 1 down` against a session whose pane has exited with code `2`
- **THEN** the command fails immediately with error code `session_ended` and a message stating `session "app" ended (exit 2)` without injecting input

#### Scenario: Wait and capture synchronization stop immediately when the pane dies mid-wait
- **WHEN** an agent runs `taimux wait app --settle 5s --timeout 30s` or `taimux capture app --wait-for "ready" --timeout 30s` and the foreground process exits with code `137` after 1 second
- **THEN** the command stops polling immediately instead of waiting for the timeout, returning error code `session_ended` (`session "app" ended (exit 137)`) along with the final captured screen when available

#### Scenario: Ended non-kept recorded session reports session_ended instead of raw tmux errors
- **WHEN** a recorded session started without `--keep` exits on its own and an agent subsequently runs `taimux capture app`, `taimux wait app`, or `taimux send app "x"`
- **THEN** the system checks the session's recording timeline for `session_exit` and returns error code `session_ended` instead of raw tmux `"no server running"` or generic missing-session output
