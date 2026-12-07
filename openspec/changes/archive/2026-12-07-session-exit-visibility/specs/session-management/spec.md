# Spec Delta

## ADDED Requirements

### Requirement: Retain exited pane on exit with --keep
The system SHALL support a `--keep` option on `taimux start` that enables tmux `remain-on-exit` for the session pane so its final screen and exit status remain inspectable after the foreground process terminates until the session is explicitly killed.

#### Scenario: Starting a session with --keep preserves the final screen after exit
- **WHEN** an agent runs `taimux start app --keep --cmd "sh -c 'echo boom; exit 7'"` and waits for the command to exit
- **THEN** the tmux session remains present with a dead pane whose final screen contains `boom` and whose exit status is `7`

#### Scenario: Killing a kept dead session cleans it up normally
- **WHEN** an agent runs `taimux kill app` on a `--keep` session whose foreground process has already exited
- **THEN** the session is terminated and removed from the namespace cleanly

#### Scenario: Listing sessions shows exited-pane status for kept sessions
- **WHEN** `taimux ls` (or `taimux ls --format json`) is executed while a `--keep` session's pane has exited with status `7`
- **THEN** the output identifies the session as exited (`pane_dead: true`, `exit_code: 7` in JSON, and an exited status indicator in text)
