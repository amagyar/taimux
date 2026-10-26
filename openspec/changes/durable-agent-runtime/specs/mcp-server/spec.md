# Spec Delta

## ADDED Requirements

### Requirement: Responsive concurrent request dispatch
The MCP server SHALL continue reading messages while tools execute and SHALL emit complete JSON-RPC responses correlated with their request IDs. Slow operations SHALL NOT prevent ping, session kill, job cancellation, or operations on another session. Execution concurrency SHALL be bounded, with reserved capacity for control operations.

#### Scenario: Ping follows a long wait
- **WHEN** a client submits a ten-second terminal wait followed by a ping before that wait completes
- **THEN** the ping response arrives before the wait response and within one second under the integration test's normal local load

#### Scenario: Kill interrupts an in-flight execution
- **WHEN** a client calls `taimux_kill` for a session whose `taimux_exec` is still waiting
- **THEN** the kill executes without waiting for the exec deadline and the observer receives the resulting terminal job state

#### Scenario: Concurrent writes preserve message framing
- **WHEN** several tool calls complete together, including a screenshot response
- **THEN** every output line contains exactly one valid response and no response bytes are interleaved

#### Scenario: Saturation preserves emergency control
- **WHEN** ordinary long-running calls exhaust execution capacity
- **THEN** excess ordinary calls receive an explicit busy response while ping, cancellation, and session termination remain serviceable

### Requirement: Request cancellation and transport shutdown
The MCP server SHALL process `notifications/cancelled` using the target request ID and cancel that request's observation context. Cancellation SHALL NOT implicitly cancel a submitted command job. Transport shutdown SHALL stop request workers and release observers without deleting running-job resources or resubmitting commands.

#### Scenario: Cancel a terminal observation
- **WHEN** a client cancels an active capture/wait request
- **THEN** its terminal polling stops promptly and the server remains available for subsequent requests

#### Scenario: Cancel an exec observer without killing its job
- **WHEN** a client cancels an in-flight `taimux_exec` request after job acceptance
- **THEN** the observer stops while the job remains available through status, output, wait, and explicit cancel tools

#### Scenario: Unknown or completed cancellation target
- **WHEN** a cancellation notification addresses an unknown or completed request ID
- **THEN** it is ignored without an unsolicited response or effects on other jobs

### Requirement: Job and literal-text tool discovery
The server SHALL advertise `taimux_job_submit`, `taimux_job_status`, `taimux_job_output`, `taimux_job_wait`, and `taimux_job_cancel`. `taimux_send` SHALL accept mutually exclusive `text` and `keys` arguments plus optional `enter` and `job_id`. Existing session, exec, mouse, wait, and capture tools SHALL remain available.

#### Scenario: Discover resumable command operations
- **WHEN** a client requests `tools/list`
- **THEN** the response includes the existing eight tools and schemas for all five job tools, output budgets, and literal-text mode

#### Scenario: Equivalent text transmission from MCP
- **WHEN** a client calls `taimux_send` with `text: "Enter"` and `enter: true`
- **THEN** the pane receives the five literal characters followed by one Enter key
