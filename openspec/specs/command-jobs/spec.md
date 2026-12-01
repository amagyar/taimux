# command-jobs Specification

## Purpose

Provides durable command identities, execution state, incremental output, and cancellation so agents can observe and resume work independently of a particular CLI or MCP request.

## Requirements

### Requirement: Durable command identity and lifecycle
The system SHALL assign each accepted shell command a unique job ID scoped to its immutable session identity. Job state SHALL distinguish running, completed, cancelled, failed, and interrupted execution. Final exit status SHALL be reported only when known, and job metadata SHALL remain readable after the initiating client disconnects.

#### Scenario: A different client resumes observation
- **WHEN** a CLI client submits a command, disconnects, and another CLI or MCP client requests its job ID
- **THEN** the second client receives the same command identity, current state, available output, and final exit status when known

#### Scenario: Session name reuse does not redirect jobs
- **WHEN** a session ends and another session is started with the same display name
- **THEN** old job IDs remain associated with the old session identity and cannot operate on the new session

### Requirement: Output independent of terminal history
The system SHALL retain command output and completion metadata independently of terminal scrollback. Output reads SHALL use byte offsets with a default 64 KiB response budget and a maximum 1 MiB budget, returning `next_offset`, `has_more`, and explicit truncation metadata. Text chunks SHALL contain valid UTF-8.

#### Scenario: Command output exceeds terminal history
- **WHEN** a command emits 60,000 lines and exits successfully
- **THEN** its exit code remains available and incremental reads recover its retained output even after the start of the output leaves scrollback

#### Scenario: An agent reads output incrementally
- **WHEN** an agent reads a running job twice using the first response's `next_offset`
- **THEN** the second response starts at that offset without repeating or silently skipping retained bytes

### Requirement: Waiting deadlines do not discard execution
The system SHALL treat a wait timeout or observation cancellation as stopping that observer, preserving the running job and its resources. Command termination SHALL require explicit cancellation, session termination, or `kill_on_timeout`. A timed-out synchronous request SHALL return its job ID and available partial output.

#### Scenario: Long command continues after timeout
- **WHEN** a command times out without `kill_on_timeout` and later finishes
- **THEN** later status/output reads return its completed result and no script required for execution was removed while still in use

#### Scenario: Explicit cancellation preserves evidence
- **WHEN** an agent cancels a running job
- **THEN** the system interrupts the job, retains partial output, and reports cancellation success only after termination is observed; an unresponsive process remains reported as running with a cancellation failure

### Requirement: Bounded durable retention
The system SHALL enforce a configurable per-job stored-output limit, defaulting to 256 MiB, and bounded read budgets. Exceeding stored-output capacity or encountering a write failure SHALL produce an explicit failure reason and retained partial output rather than a successful complete result. Completed jobs SHALL remain available until explicit pruning.

#### Scenario: Output storage limit is reached
- **WHEN** a running job reaches its configured output-storage limit
- **THEN** the controller stops further command execution, reports `output_limit_exceeded`, and keeps readable partial output with an incomplete-output indicator

#### Scenario: Disk write fails
- **WHEN** the output or metadata store cannot accept a write
- **THEN** the job reports a storage failure and does not claim that its complete output was retained

### Requirement: Restart reconciliation without command replay
After controller restart, the system SHALL reconcile persisted jobs with live session/process state. It SHALL preserve confirmed completed results and classify execution whose completion cannot be established as interrupted. It SHALL NOT automatically resubmit a previously accepted command.

#### Scenario: Controller crashes after command acceptance
- **WHEN** the controller restarts with a persisted running job whose final state cannot be established
- **THEN** it reports interrupted execution with available output and does not execute that command a second time

### Requirement: Equivalent CLI and MCP job operations
The system SHALL expose submit, status, output, wait, and cancel through `taimux job <operation>` and `taimux_job_<operation>` MCP tools. Both interfaces SHALL return the same job identity, lifecycle, error reasons, and output offsets for equivalent operations.

#### Scenario: CLI submission is observed over MCP
- **WHEN** a job is submitted using `taimux job submit` and read using `taimux_job_output`
- **THEN** the MCP response addresses the same retained output and lifecycle state as the CLI job commands
