# Tasks

## 1. Establish shared service and controller ownership

- [x] 1.1 Integrate the session identity/endpoint contract from `secure-session-control` into transport-neutral lifecycle and interaction DTOs; verify CLI and MCP resolve identical session identities and structured errors.
- [x] 1.2 Add single-controller startup under an interprocess lock with bounded owner-only RPC; verify two independent CLI processes create only one controller and arbitrary endpoint/PID/host-execution arguments are rejected.
- [x] 1.3 Route existing CLI/MCP mutations through the controller and expose application lifecycle hooks; verify cross-process action sequences cannot interleave and hooks fire once per accepted operation.
- [x] 1.4 Document controller lifecycle, supported shell adapters, and legacy-session limitations; verify an unsupported shell or TUI rejects exec before input injection.

## 2. Persist command output and completion independently of scrollback

- [x] 2.1 Add the persistent raw pane-output tap and private spool before accepting a job; verify output collection survives observer disconnection and does not depend on capture-pane history.
- [x] 2.2 Implement sh/bash and zsh command-boundary/readiness adapters with a separate completion channel inside the registered sandbox policy; verify exports/cwd persist and successful completion does not require unrestricted tmux access.
- [x] 2.3 Persist accepted job identity, owned scripts, output ranges, lifecycle, and final status atomically; verify a timed-out observer cannot delete resources still needed by a running command.
- [x] 2.4 Add incremental text reads using stream byte offsets and explicit normalization/truncation metadata; verify valid UTF-8 chunk boundaries and retrieval of all retained output from `seq 1 60000` after scrollback eviction.
- [x] 2.5 Enforce validated response/storage budgets and explicit storage failures; verify 64 KiB default/1 MiB maximum reads, a reduced test storage cap, disk-write failure, and `output_limit_exceeded` preserve partial evidence without false success.
- [x] 2.6 Document combined PTY output semantics, limits, and durable result locations; verify examples distinguish unknown exit status from completed nonzero commands.

## 3. Implement ownership, cancellation, and restart behavior

- [x] 3.1 Reject overlapping exec/unrelated send/mouse with `session_busy` and the owning job ID; reproduce the first-timeout/second-command scenario and verify no second script enters a terminal queue.
- [x] 3.2 Allow explicitly job-associated input while keeping idle-TUI input sequences atomic; verify matching/mismatched job IDs and multi-key/mouse concurrency across CLI and MCP.
- [x] 3.3 Separate observer timeout/cancellation from explicit job interruption; verify a job continues after observation ends, `kill_on_timeout` requests interruption, and unresponsive cancellation is reported without silently killing the session.
- [x] 3.4 Reconcile controller restart, shell exit/replacement, session death, and late completion; verify persisted terminal results survive, uncertain jobs become interrupted, and no accepted command is automatically replayed.
- [x] 3.5 Keep capture/status/session kill independent of a running job's mutation ownership; verify those operations finish while an exec observer is waiting and emergency termination still stops managed descendants.
- [x] 3.6 Document busy errors, explicit associated input, cancellation outcomes, and result retention/cleanup; verify every behavior has a runnable CLI example and matching MCP fields.

## 4. Expose jobs and explicit text through CLI and MCP

- [x] 4.1 Add `job submit/status/output/wait/cancel` and the five `taimux_job_*` tools using the shared service; verify CLI submission can be observed/cancelled through MCP and vice versa.
- [x] 4.2 Adapt synchronous exec to submit-and-wait with job metadata and consistent JSON/text process status; verify completed exit 42 propagates in both formats and timeout returns partial output plus a resumable job ID.
- [x] 4.3 Add mutually exclusive CLI `--text` and MCP `text` input modes with optional `enter`/`job_id`; verify literal `Enter`, `C-c`, `-X`, multiline Unicode, and existing named-key calls reach the pane correctly.
- [x] 4.4 Validate regex/input/render options before any action and publish matching CLI help/tool schemas; verify invalid expressions or ambiguous inputs leave the terminal unchanged and schemas describe job/output limits.

## 5. Make MCP responsive and cancellation-aware

- [x] 5.1 Separate the reader, bounded dispatch, and serialized response writer; verify a ping following a ten-second wait returns within one second and concurrent screenshot/text responses remain valid complete JSON lines.
- [x] 5.2 Track request contexts by JSON-RPC ID and route cancellation notifications; verify active observation stops, unknown/completed cancellation targets have no effect, and cancelling exec observation leaves the accepted job available.
- [x] 5.3 Reserve control capacity and reject ordinary overload without an unbounded queue; saturate normal calls and verify ping, job cancellation, and session kill remain serviceable.
- [x] 5.4 Join request workers and release owned readers on shutdown/EOF without killing persistent jobs; verify pipe-based shutdown tests and subsequent CLI access to jobs submitted before MCP disconnect.
- [x] 5.5 Update MCP configuration/help and controller lifecycle documentation; verify existing eight tools remain discoverable alongside job tools and wire examples match the actual schema.

## 6. Validate cross-interface recovery

- [x] 6.1 Run `go test ./...`, relevant concurrency cases with `go test -race`, and `go vet ./...`; verify stateful exec, long output, timeout/resume, cross-process ownership, controller recovery, and saturated MCP behavior on macOS and Linux.
