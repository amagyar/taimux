# Spec Delta

## MODIFIED Requirements

### Requirement: Job and literal-text tool discovery
The server SHALL advertise `taimux_job_submit`, `taimux_job_status`, `taimux_job_output`, `taimux_job_wait`, and `taimux_job_cancel`. `taimux_send` SHALL accept mutually exclusive `text` and `keys` arguments plus optional `enter` and `job_id`. Existing session, exec, mouse, wait, and capture tools SHALL remain available.

#### Scenario: Discover resumable command operations
- **WHEN** a client requests `tools/list`
- **THEN** the response includes the existing nine non-job tools and schemas for all five job tools, output budgets, and literal-text mode

#### Scenario: Equivalent text transmission from MCP
- **WHEN** a client calls `taimux_send` with `text: "Enter"` and `enter: true`
- **THEN** the pane receives the five literal characters followed by one Enter key

### Requirement: MCP support for keep-on-exit and session_ended diagnostics
The MCP server SHALL accept an optional boolean `keep` argument on `taimux_start`, include `pane_dead` and `exit_code` in `taimux_list` and `taimux_capture` structured outputs when a pane has exited, and surface `session_ended` errors consistently across `taimux_send`, `taimux_mouse`, `taimux_wait`, and `taimux_capture`.

#### Scenario: Starting a kept session via MCP
- **WHEN** an MCP client invokes `taimux_start` with `name: "app"`, `command: "sh -c 'exit 5'"`, and `keep: true`
- **THEN** the session is created with `remain-on-exit` enabled and subsequent `taimux_capture` returns `pane_dead: true` and `exit_code: 5` after the command exits

#### Scenario: MCP send against a dead pane returns session_ended
- **WHEN** an MCP client invokes `taimux_send` on a session whose pane has exited with status `5`
- **THEN** the tool returns an error with code `session_ended` identifying exit status `5`

#### Scenario: Text-only capture with region preserves session_ended diagnostics
- **WHEN** an MCP client invokes `taimux_capture` with `region: "0,0,40,10"` and without `screenshot: true` on an exited recorded session
- **THEN** the server does not invoke screenshot validation and preserves `session_ended` diagnostics rather than misreporting `session_not_found`

### Requirement: Host policy ceiling for MCP tool arguments
The MCP server SHALL enforce host configuration as a policy ceiling that agent tool calls cannot weaken, returning `policy_violation` on violations. `taimux_start` SHALL reject disabling sandboxing or downgrading `full` to `native` (allowing `native` to `full`), and SHALL honor `mcp.require_watcher`. Container `image` overrides and `taimux_kill` with `all: true` SHALL require host opt-in (`mcp.allow_image_override`, `mcp.allow_kill_all`, defaulting to `false`).

#### Scenario: Agent cannot disable sandbox via taimux_start
- **WHEN** the MCP server runs with `sandbox.enabled: true` and an agent invokes `taimux_start` with `"sandbox": false`
- **THEN** the server rejects the call with error code `policy_violation` and does not start a session

#### Scenario: Agent cannot downgrade full containment to native
- **WHEN** the MCP server runs with `sandbox.enabled: true` and `sandbox.containment: "full"` and an agent invokes `taimux_start` with `"containment": "native"`
- **THEN** the server rejects the call with error code `policy_violation` and does not start a session

#### Scenario: Agent can tighten native containment to full
- **WHEN** the MCP server runs with `sandbox.enabled: true` and `sandbox.containment: "native"` and an agent invokes `taimux_start` with `"containment": "full"`
- **THEN** the server accepts the tightening request and routes it through normal full-containment validation

#### Scenario: Image override and kill-all are denied by default
- **WHEN** an agent invokes `taimux_start` with an explicit `image` or invokes `taimux_kill` with `"all": true` while the corresponding `mcp.allow_*` option is false (default)
- **THEN** the server rejects the call with error code `policy_violation`

#### Scenario: List and capture report session protection
- **WHEN** an agent invokes `taimux_list` or `taimux_capture` on an active session
- **THEN** the structured response includes the session's `protection` level (`protected`, `unrestricted`, or `legacy_unverified`)

## ADDED Requirements

### Requirement: MCP error reporting and sanitized diagnostics
When `taimux_send`, `taimux_mouse`, `taimux_wait`, `taimux_capture`, or `taimux_exec` fails alongside partial output (including wait timeouts, cancellation, or PNG encoding failure), the MCP tool response SHALL include an explicit structured error block alongside any partial result. Job lookup failures SHALL return sanitized `job_not_found` messages without host filesystem paths or raw syscall strings, and non-ENOENT errors SHALL NOT be misclassified as `job_not_found`.

#### Scenario: Wait timeout returns structured error alongside partial capture
- **WHEN** an MCP client invokes `taimux_wait` or `taimux_send` with `wait_for` and the wait times out
- **THEN** the response sets `isError: true` and includes both the latest capture metadata and a structured error block identifying the timeout reason

#### Scenario: Exec failure with partial result includes error details
- **WHEN** an MCP client invokes `taimux_exec` and observation times out or is cancelled after job submission
- **THEN** the response sets `isError: true` and includes both the `ExecResult` metadata (`job_id`, `state`) and the structured error details

#### Scenario: Missing job does not leak host filesystem paths
- **WHEN** an MCP client invokes `taimux_job_status`, `taimux_job_output`, `taimux_job_wait`, or `taimux_job_cancel` with a non-existent `job_id`
- **THEN** the response returns `job_not_found` with a sanitized message containing no host state directory paths or raw syscall text

### Requirement: MCP parameter validation and indefinite job waits
`taimux_job_wait` SHALL treat explicit `timeout_ms: 0` as an indefinite wait while defaulting to 30 seconds when omitted. All 14 MCP tool schemas SHALL declare `additionalProperties: false`, and validation SHALL reject omitted or null arguments, non-positive `cols`/`rows` on `taimux_start`, drags missing `to_col`/`to_row` on `taimux_mouse`, and out-of-range `limit`/`offset` on `taimux_job_output` with structured `invalid_argument` errors.

#### Scenario: Explicit zero timeout on taimux_job_wait waits indefinitely
- **WHEN** an MCP client invokes `taimux_job_wait` with `timeout_ms: 0` on a running job
- **THEN** the server waits until the job completes or the request is cancelled rather than falling back to 30 seconds

#### Scenario: Drag action without destination coordinates is rejected
- **WHEN** an MCP client invokes `taimux_mouse` with `action: "drag"`, `col: 1`, `row: 1`, and omits `to_col` or `to_row`
- **THEN** the server rejects the call with `invalid_argument` instead of dragging to `(0, 0)`

#### Scenario: Invalid or omitted MCP tool arguments return structured invalid_argument
- **WHEN** an MCP client calls a tool with omitted/null `arguments`, wrong field types, non-positive `cols`/`rows` on `taimux_start`, or `limit: 0` on `taimux_job_output`
- **THEN** the server rejects the call with a structured `invalid_argument` error rather than raw Go JSON unmarshal errors or silent defaults
