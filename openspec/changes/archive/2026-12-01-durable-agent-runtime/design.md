# Design

## Context

`exec.go` sources temporary scripts, waits on a shell-triggered tmux unlock, then extracts markers from a 50,000-line capture. Request return removes those scripts even when execution is pending. CLI and MCP each assemble low-level options, and MCP `Serve` handles each request inline. See `proposal.md` and the three delta specs for the resulting behavior changes.

## Goals / Non-Goals

**Goals:** separate command execution from observation; preserve the existing stateful shell; make cross-process ownership enforceable; retain output beyond terminal history; give both transports the same application operations and errors.

**Non-Goals:** distributed scheduling, transparent replay of arbitrary shell commands after crashes, an unrestricted host-side execution broker, or perfect reconstruction of stdout/stderr as separate pipes from a shared PTY. Output remains the command's ordered combined terminal stream, with documented terminal-control normalization for text responses.

## Decisions

### 1. Share one application service and one persistent controller per session

Create a transport-neutral service for lifecycle, exec/jobs, send, mouse, wait, and capture. CLI and MCP become argument/result adapters. The service resolves immutable session identity and endpoint from `secure-session-control`; an interprocess startup lock ensures a single controller. Use a local, owner-only RPC endpoint with bounded messages. No RPC accepts an arbitrary host shell command, endpoint path, or PID: execution always resolves to the registered pane inside its existing policy.

The controller outlives requests and owns mutation dispatch, shell readiness, output collection, job metadata, and optional recording hooks. It starts lazily for compatible legacy unrestricted sessions, but never invents an upgraded protection claim for old sandboxed sessions. It can reattach after a controller crash using persisted state and a session-private stream spool; uncertain job completion is reported as interrupted, never retried automatically.

Alternative considered: per-command file locks around current `Exec`. Those prevent some overlap but leave resources owned by a short-lived client and cannot supply reliable resume or cancellation.

### 2. Persist a stream before dispatch and separate completion from screen contents

Attach an unfiltered pane-output tap before accepting jobs, writing raw terminal bytes to a session-private spool independent of scrollback. Use the managed shell adapter's command-boundary framing in that raw stream to assign byte ranges; use a dedicated side channel for command completion/exit status rather than a marker looked up in a captured screen. The tap/spool must stay alive if an observer or controller connection exits. Keep command scripts until the job is terminal, and retain their ownership in the persisted job record.

The shell adapter sources commands in the existing shell so cwd, exports, and supported shell settings persist. Initial adapters support POSIX sh/bash and zsh; reject unsupported shells or a TUI occupying the pane before dispatch. Observe shell/pane death and replacement (`exit`, `exec`, fatal shell settings) explicitly; missing completion never becomes exit code zero. Readiness comes from shell protocol acknowledgement, not a regex guessed from the prompt. Shell completion signaling must not require access to an unrestricted tmux server.

Keep raw output for diagnostics; API text normalizes PTY newlines/control framing and replaces invalid UTF-8 explicitly. Offsets identify consumed positions in the retained stream, not string character indexes. Chunk boundaries never split a valid UTF-8 sequence, and metadata reports bytes consumed, next offset, and whether more retained output exists. Unknown escape sequences cannot impersonate a final status; completion is read from the side channel and cross-checked against job identity.

Alternative considered: redirect sourced commands through `tee` or a pipeline. Common pipeline/subshell behavior loses shell state and redirection changes TTY detection. A PTY stream tap preserves terminal semantics and still survives scrollback eviction.

### 3. Separate mutation ownership from observation and cancellation

The controller atomically claims an idle managed shell for a job before injecting its complete invocation. A second exec or unrelated send/mouse receives `session_busy` with that job ID; there is no implicit pending terminal-command queue. An explicit matching `job_id` authorizes interactive input to that job. For idle TUIs, dispatch each multi-key or mouse sequence atomically, then release the dispatch lock before waiting for visual conditions. Read-only captures and status never take the mutation lock for their whole duration.

A wait deadline or MCP cancellation ends only observation. `kill_on_timeout` and `job cancel` request interruption and verify the resulting state. Start with the shell foreground process group's interrupt, then return a cancellation failure if it does not exit within two seconds; do not silently escalate to killing the session. Emergency session kill bypasses this path. Job IDs are random opaque identifiers tied to session ID, and metadata is atomically replaced after durable acceptance and terminal transitions.

Alternative considered: automatically enqueue overlapping calls. Rejecting with an explicit owner is easier for an agent to reason about and avoids an input action executing long after its original observation deadline.

### 4. Define bounded, resumable operations in both interfaces

Add CLI `job submit/status/output/wait/cancel` and MCP `taimux_job_*` equivalents. Existing `exec` submits and waits, preserving its existing fields while adding `job_id`, state, and pagination metadata. A timed-out exec uses the existing `exit_code: -1` sentinel; the job status model uses a nullable final exit code until known. Completed nonzero commands set both text and JSON CLI process status; this intentionally tightens the main spec's former JSON-only alternative.

Output reads default to 64 KiB, max 1 MiB. Stored output defaults to 256 MiB per job, configurable through one validated runtime setting; exceeding it stops the job with `output_limit_exceeded`, retaining partial data. Disk errors must likewise mark incomplete output. Retain completed results across session termination; destructive cleanup is explicit and must never prune running jobs. Advertise limits and error reasons in help, tool schemas, and result types.

Literal mode is `send <name> --text <payload>` / MCP `text`, mutually exclusive with keys. Existing keys stay compatible; protect tmux option parsing with an option terminator and route literal text using literal injection. Validate the whole action before injection, including regex and screenshot options. Capture page limits are implemented separately by `accurate-terminal-capture`.

### 5. Keep the MCP reader independent of execution

Separate parsing, dispatch, and serialized response writing. Track in-flight contexts by the full JSON-RPC ID representation. Use a bounded ordinary worker budget of 16 and a separate control budget of four for status/cancel/kill; ping and cancellation notification routing remain cheap and do not enter the ordinary queue. Saturated ordinary calls receive a structured busy result rather than an unbounded queue. Never hold a writer lock while running a tool or rendering an image.

Handle `notifications/cancelled` by cancelling its observer context. Unknown notifications remain ignorable; cancellation has no response of its own. On EOF or shutdown cancel observers, join dispatch workers, and close owned transport readers to release blocked scans, while persistent controllers/jobs keep their documented lifetime. Preserve newline-delimited framing and existing tool names/protocol negotiation.

Alternative considered: only run `HandleRequest` in unbounded goroutines. That avoids the immediate blocking defect but creates uncontrolled resource consumption and still needs serialized output and lifecycle tracking.

## Risks / Trade-offs

- [Persistent process and spool complexity] → Prove disconnect, controller restart, shell replacement, and late completion with integration fixtures; report interrupted state when certainty is impossible.
- [Background process output overlaps later work] → Document combined PTY semantics; attribute only framed command ranges and preserve raw diagnostics rather than promising separate stdout/stderr isolation.
- [A human types during a job] → Human interactive attachment remains an explicit override; detect protocol loss and report interrupted state instead of issuing another command blindly.
- [Results accumulate on disk] → Enforce per-job limits, expose retained storage in diagnostics, and document explicit cleanup of terminal jobs without automatic silent deletion.
- [Cross-change overlap] → Apply endpoint routing from `secure-session-control` first; recording consumes lifecycle hooks, while capture owns only its response pagination/rendering.

## Migration Plan

1. Introduce service DTOs, session controller startup/identity, stream capture, and durable job storage.
2. Switch existing exec and input paths to controller ownership, preserving successful stateful workflows and adding explicit compatibility notes for busy/JSON status behavior.
3. Add job commands/tools, then concurrent MCP dispatch and cancellation. Avoid enabling concurrency while the old unsynchronized mutation paths remain reachable.
4. Validate CLI↔MCP jobs, 60,000-line output, timeout followed by another exec, request disconnect, and controller recovery. Rollback stops/reconciles controllers explicitly and retains job files for diagnosis; old binaries must not consume new private job state.

## Review Coverage

Owns findings 4 (timeout queue loss), 5 (scrollback result loss), and 8 (MCP blocking), plus enhancements for a persistent controller, independent command results, shared service, and explicit literal text. Capture response bounds live in `accurate-terminal-capture`; recording hooks are implemented by `reliable-session-recording`.
