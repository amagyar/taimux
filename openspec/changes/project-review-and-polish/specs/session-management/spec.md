# Spec Delta

## MODIFIED Requirements

### Requirement: Environment diagnostics command
The system SHALL provide a `taimux doctor` command that verifies `tmux` availability and version compatibility (`>= 3.2`), discovered fonts and active font resolution chain, available sandbox backends, loaded configuration files with project trust status, and effective sandbox and MCP policies (including `require_watcher`). In `--format json` mode, fields SHALL use consistent `snake_case` keys, empty lists SHALL serialize as `[]`, and failures SHALL emit structured JSON error output.

#### Scenario: Doctor reports healthy environment
- **WHEN** `taimux doctor` (or `taimux doctor --format json`) is executed on a system with `tmux >= 3.2` in `$PATH`
- **THEN** the system outputs the resolved `tmux` binary path, version, active font resolution chain, sandbox driver status, loaded global/project config paths with trust status, and effective sandbox and MCP policies (including `require_watcher`) with exit code 0

#### Scenario: Doctor JSON uses consistent snake_case and non-null slices
- **WHEN** `taimux doctor --format json` is executed on a host with no local Nerd Fonts installed
- **THEN** `effective_sandbox` serializes all fields in `snake_case` (such as `enabled`, `containment`, `allow_network`) and `discovered_fonts` serializes as `[]` rather than `null`

#### Scenario: Doctor reports missing tmux
- **WHEN** `taimux doctor` (or `taimux doctor --format json`) is executed and `tmux` is not found in `$PATH` or configuration
- **THEN** the system outputs an actionable error message (as structured JSON in `--format json` mode) and exits with a non-zero status code

### Requirement: Watcher-gated execution and watcher visibility
The system SHALL support `--require-watcher` on `taimux start` and `mcp.require_watcher` in configuration. When a session requires a watcher, `exec`, `send`, mouse (`click`, `scroll`, `taimux_mouse`), and `job_submit` SHALL fail with error code `no_watcher` while no read-only human watcher is attached. `ls` (`taimux_list`) and `capture` (`taimux_capture`) SHALL report the active read-only `watchers` count for each session.

#### Scenario: Unwatched execution is rejected when require-watcher is enabled
- **WHEN** a session is started with `--require-watcher` (or `mcp.require_watcher: true`) and no read-only human watcher is attached
- **THEN** invoking `exec`, `send`, `click`, `scroll`, `taimux_mouse`, or `job_submit` fails with error code `no_watcher` without sending input to the pane

#### Scenario: Execution succeeds once a human watcher attaches
- **WHEN** a read-only human watcher attaches via `taimux attach -w` to a session started with `--require-watcher`
- **THEN** `exec`, `send`, `click`, `scroll`, `taimux_mouse`, and `job_submit` succeed and `ls` and `capture` report `watchers >= 1`

## ADDED Requirements

### Requirement: Shared viewport dimension bounds
Both `start` and `resize` SHALL enforce the same viewport dimension bounds (`1..1000` columns and `1..500` rows, with `0` on `start` selecting the configured default).

#### Scenario: Out-of-bounds viewport dimensions are rejected consistently
- **WHEN** `taimux start app --cols 1200 --rows 30` or `taimux resize app --cols 1200 --rows 30` is executed
- **THEN** both commands fail with `invalid_argument` stating the shared maximum viewport bounds

### Requirement: Output format validation and JSON error consistency
CLI commands that accept `--format` SHALL accept only `text` or `json` and SHALL fail with `invalid_argument` on unsupported values. In `--format json` mode, CLI commands SHALL emit structured JSON error payloads on failure without HTML-escaping `<`, `>`, or `&`. In text mode, `taimux exec` SHALL indicate when output exceeded the initial page and print the `job_id` for reading remaining output.

#### Scenario: Unsupported --format value is rejected
- **WHEN** a user runs `taimux ls --format yaml` or `taimux job status <id> --format jsn`
- **THEN** the command exits non-zero with an `invalid_argument` error instead of silently falling back to a default format

#### Scenario: CLI command failure emits structured JSON in --format json mode
- **WHEN** a user runs `taimux start app --format json` or `taimux click app bad 0 --format json` and the operation fails
- **THEN** stdout contains a structured JSON error payload with `error` and `message` fields and the process exits non-zero

#### Scenario: Truncated exec text output directs the user to job output
- **WHEN** `taimux exec app --cmd "..."` produces more than the initial 64 KiB page in text mode
- **THEN** the output appends a truncation marker naming the `job_id` and `next_offset` for retrieving remaining bytes
