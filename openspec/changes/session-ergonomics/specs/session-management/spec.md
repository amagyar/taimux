# Spec Delta

## MODIFIED Requirements

### Requirement: Manual viewport geometry lock
The system SHALL create sessions with fixed terminal dimensions (`--cols` and `--rows`, defaulting to configured values such as 120x36) and set `window-size manual` so attaching human clients never resize the agent's terminal viewport. The system SHALL also provide `taimux resize <name> --cols <W> --rows <H>` to explicitly resize a session's manual viewport dimensions and deliver `SIGWINCH` to the running application while preserving `window-size manual`.

#### Scenario: Session starts with manual window size
- **WHEN** `taimux start app --cols 100 --rows 30` is executed
- **THEN** the session `app` is created at 100 columns by 30 rows with `window-size manual` enabled on the window

#### Scenario: Attaching from a larger terminal preserves agent geometry
- **WHEN** a human attaches to session `app` from a 200x60 terminal window
- **THEN** the pane dimensions inside session `app` remain 100 columns by 30 rows

#### Scenario: Explicitly resizing a session viewport
- **WHEN** `taimux resize app --cols 80 --rows 24` is executed on a running 100x30 session
- **THEN** the window and pane resize to 80x24, `window-size manual` remains enabled, and subsequent `capture` reports `cols: 80, rows: 24`
