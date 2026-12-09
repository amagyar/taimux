# taimux

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/amagyar/taimux/badge)](https://scorecard.dev/viewer/?uri=github.com/amagyar/taimux)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/17765/badge)](https://www.bestpractices.dev/projects/17765)

`taimux` is an agent-ergonomic terminal multiplexer CLI and MCP server built in Go that wraps an isolated `tmux` server (`-L taimux`) with deterministic viewport sizing, synchronous command execution, TUI settle detection, fast native Go PNG screenshots with Nerd Font support, human watch mode with an emergency kill switch, and config-driven sandboxing.

## Requirements

- `tmux >= 3.2` in `$PATH` (or configured via global `~/.config/taimux/config.yaml` / `--tmux-bin`)

## Installation

```bash
# Run directly via npx (zero postinstall scripts; resolves @taimux/cli-<os>-<arch> via optionalDependencies)
npx -y taimux doctor

# Install globally via npm / pnpm / bun
npm install -g taimux

# Install via Homebrew (macOS & Linux)
brew install amagyar/tap/taimux

# Or build from source with Go 1.26+
go build -o taimux ./cmd/taimux
```

### Verifying Release Artifacts

GitHub Releases publish SHA-256 checksums (`checksums.txt`), per-archive SPDX SBOMs (`*.sbom.spdx.json`), GitHub SLSA build provenance attestations, and a keyless Sigstore cosign signature (`checksums.txt.sig`) and certificate (`checksums.txt.pem`):

```bash
# 1. Verify the keyless Sigstore cosign signature on checksums.txt
cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity-regexp '^https://github\.com/amagyar/taimux/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  checksums.txt

# 2. Verify downloaded release archives and SBOMs against checksums.txt
shasum -a 256 -c checksums.txt --ignore-missing
```

For local snapshot builds without OIDC credentials, run `goreleaser release --snapshot --clean --skip=sign`.

## Session Management & Human Oversight Commands

```bash
# Verify tmux installation, font resolution chain, config trust, and effective sandbox/MCP policies
taimux doctor
taimux version --format json

# Trust (or revoke/list) project directories allowed to load local .taimux.yaml overrides
taimux trust .
taimux trust --list
taimux trust --revoke .

# Start a new isolated session with locked manual viewport dimensions (120x36 default; bounds 1..1000 x 1..500)
# Optional flags: -C/--workdir, --cmd or positional `-- command...`, --sandbox, --containment,
# --sandbox-engine, --sandbox-image, --sandbox-driver, --record, --record-dir, --keep, --require-watcher.
# Global persistent flags: --socket <namespace>, --tmux-bin <path>.
taimux start dev --cols 120 --rows 36
taimux start dev -C /path/to/repo -- /bin/sh

# Require an active read-only human watcher (`taimux attach -w`) before allowing exec/send/mouse/job_submit
# (returns error code `no_watcher` when `watchers == 0`; can also be enforced globally via `mcp.require_watcher: true`)
taimux start guarded --require-watcher

# Keep the pane open after the foreground command exits (remain-on-exit) so the final screen and exit code stay inspectable
taimux start app --keep --cmd "my-tui-app"

# List active sessions (text table shows running / exited (N) status and WATCHERS count; JSON includes pane_dead, exit_code, watchers)
taimux ls
taimux ls --format json

# Launch the unified live monitoring board across all local taimux namespaces (alias: `taimux monitor`)
# Filter to a single namespace with `--socket <name>`, or tune refresh cadence with `--interval 500ms`.
# Controls: j/k or mouse click to select, Enter/w or double-click for read-only watch (`attach -w`),
# a for interactive attach, z to zoom preview, h/l/J/K or wheel to pan/scroll, e for events/recording drawer,
# Ctrl+K for immutable-ID emergency kill with confirmation, ? for help, q to quit.
taimux top
taimux --socket project-b top --interval 500ms

# Attach interactively as a human
taimux attach dev

# Attach in read-only, size-locked WATCH mode with status HUD and Ctrl+K emergency kill switch
# Ctrl+K stops this session and its tracked processes within the backend's cleanup scope.
# Ctrl+B then d only detaches.
# Interactive clients keep their normal Ctrl+K behavior.
taimux attach -w dev

# Resize a running session's locked manual viewport dimensions (preserves window-size manual)
taimux resize dev --cols 80 --rows 24

# Terminate a specific session or all taimux sessions
taimux kill dev
taimux kill --all
```

## Agent Interaction Commands (`exec`, `send`, `click`, `scroll`, `wait`, `capture`)

```bash
# Execute a synchronous command in the stateful shell (runs inside the session pane, preserves env vars & cwd, and captures structured output + exact exit code independently of pane scrollback)
taimux exec dev "export FOO=bar && go test ./..."
taimux exec dev "echo \$FOO" --format json

# Send interactive keystrokes to a TUI or REPL and wait for the screen to settle or match/clear a pattern
taimux send dev "Down" "Down" "Enter" --settle 250ms
taimux send dev "2 + 2" --enter --wait-for "^>>> " --timeout 5s
taimux send dev --text "explain this" --enter --enter-delay 300ms --wait-for-gone "Thinking\\.\\.\\." --settle 500ms --timeout 30s
taimux send dev "next question" --enter --wait-for-new "And now\\?" --timeout 10s

# Click, double-click, or drag at 0-based (col, row) coordinates shown by --ruler, or target visible text via --match (SGR 1006 mouse events)
taimux click dev 24 8 --settle 200ms
taimux click dev --match "Ask anything\\.\\.\\." --settle 200ms
taimux click dev --match "Submit" --index 1 --offset 2,0
taimux click dev 24 8 --button right --double --screenshot /tmp/dev-click.png
taimux click dev 10 5 --drag-to 30,5 --settle 200ms

# Scroll the mouse wheel up or down at 0-based (col, row) coordinates
taimux scroll dev 15 10 down --lines 3 --settle 150ms

# Pause intentionally or wait for terminal settle / regex appearance or disappearance
taimux wait dev --for 2s --settle 250ms
taimux wait dev --wait-for-gone "⠋|⠙|⠹|⠸" --settle 500ms --timeout 60s

# Capture the current visible viewport state (plain text or structured JSON with cursor_x, cursor_y, cursor_visible, scrollback, styles, text/screenshot --region crop, --trim, and scaled screenshots)
taimux capture dev
taimux capture dev --region 0,0,80,36 --trim
taimux capture dev --scrollback 100 --styles --format json
taimux capture dev --screenshot /tmp/dev.png --ruler
taimux capture dev --screenshot /tmp/dialog.png --region 10,5,40,12 --scale 2

# Capture a kept dead pane's final screen without wait flags (reports pane_dead/exit_code in JSON or [session "..." ended (exit N)] in text).
# Mutations (send/click/scroll) and waits (wait/capture --settle/--wait-for) against an exited pane or recorded ended session fail immediately with code "session_ended".
taimux capture app --format json

# Bounded incremental captures (64 KiB default page, 1 MiB max; continuations read the original snapshot)
taimux capture dev --scrollback 500 --max-bytes 4096 --format json
taimux capture dev --cursor '<next_cursor>' --max-bytes 4096 --format json
```

### Capture coordinates, Unicode width, and limits

- **Viewport-relative imagery vs. snapshot-relative text:** Screenshots, `--region` crops, `--ruler` margins, `cursor_x`/`cursor_y`, and `click`/`scroll` targets are always relative to the visible pane—even when `--scrollback` is requested. Textual scrollback and `--styles` rows are relative to the captured snapshot, with `viewport_start_row` reporting where the visible viewport starts inside that snapshot.
- **Unicode cell policy:** Parsing, style spans, rulers, crops, and PNG rasterization share one pinned UTF-8 grapheme/width policy matching default macOS/Linux tmux (`East Asian Ambiguous = 1 cell`, CJK Wide/Fullwidth = `2 cells`, combining marks = `0 cells`, VS16/ZWJ emoji = `2 cells`). Fallback fonts may differ visually in emoji art, but occupied cell positions and following columns remain aligned.
- **Bounded pagination:** `capture`, `send`, `mouse`, `scroll`, and `wait` bound returned text via `--max-bytes` / `max_bytes` (default `65536`, max `1048576`) without splitting UTF-8 or grapheme clusters. Selected snapshots retain up to `16 MiB` of newest complete rows (reporting `omitted_rows`/`omitted_bytes` if capped) in a private `128 MiB` per-namespace cache shared across CLI and MCP with a 5-minute sliding expiry. Truncated text responses end with a `[taimux: truncated ...]` annotation; JSON/MCP return `snapshot_id`, `has_more`, `next_cursor`, `text_start_row`, and `text_start_col`. Continuations (`--cursor` / `cursor`) cannot be combined with new `scrollback`, `wait`, `styles`, `trim`, `region`, `ruler`, `scale`, or `screenshot` selectors, and return `budget_too_small`, `invalid_cursor`, or `cursor_expired` on errors.
- **Shared validation limits:** CLI, MCP, and standalone/recorder rendering enforce identical limits before injecting input or allocating images: `scale` in `[0.25, 4]`, `font_size` in `[6, 48]`, `scrollback` in `[0, 50000]`, crop regions strictly inside the viewport, and at most `16,000,000` pixels for both unscaled source and scaled destination images.

## Durable command jobs

CLI and MCP share an application service and one persistent controller per
immutable session. A private startup lock selects one controller even when
independent clients connect together. Controllers serialize complete input
actions; viewport waits release mutation ownership. Capture, status, cancellation,
and session termination remain available while a job runs.

`exec` submits a durable job and observes it. Both text and JSON formats return
the command's exact nonzero process status. A timeout returns `exit_code: -1`,
`timed_out: true`, the `job_id`, and available output; it stops observation while
the command continues. MCP request cancellation and transport disconnection also
stop observation without deleting the accepted job or its scripts.

```bash
# Save the returned job_id; every job operation defaults to JSON output.
taimux job submit dev 'printf before; sleep 5; printf after'
taimux job status '<job-id>'
taimux job output '<job-id>' --offset 0 --limit 65536
taimux job wait '<job-id>' --timeout 30s
taimux job cancel '<job-id>'

# Resume a timed-out synchronous request using the same job_id.
taimux exec dev 'sleep 5; echo done' --timeout 1s --format json
taimux job output '<job-id>' --format text

# Literal text is separate from named keys; both can append Enter.
taimux send dev --text 'Enter C-c -X' --enter
taimux send dev Down Down Enter
```

While a job owns the pane, unrelated exec, keyboard, and mouse requests return
`session_busy` with the owning `job_id`; they never enter a hidden terminal queue.
Explicitly associate interactive input with that job:

```bash
taimux job submit dev 'read -r answer; printf "answer=%s\n" "$answer"'
taimux send dev --text 'hello' --enter --job-id '<job-id>'
taimux click dev 4 2 --job-id '<job-id>'
```

`job cancel` and `exec --kill-on-timeout` request an interrupt. Cancellation is
confirmed only after termination or a fresh shell acknowledgement. An unresponsive
job returns `cancellation_failed` after two seconds and remains running; ordinary
cancellation never kills the session. Use `taimux kill <name>` for emergency
termination of the managed session and its supported descendant scope.

The initial shell adapters support idle POSIX sh/bash and zsh. Commands are sourced
in the existing shell, preserving cwd, exports, and supported shell settings.
Exec rejects unsupported shells and occupied TUIs before injecting a wrapper;
use `send` for REPLs and interactive programs. Human input or shell replacement
can invalidate the protocol; uncertain completion is `interrupted`, with a null
exit status, and accepted commands are never automatically replayed. A shell
`exit`, `exec`, or fatal option cannot turn missing completion into exit code zero.
Controllers can start lazily for compatible legacy unrestricted sessions, but
legacy sessions retain `legacy_unverified` protection rather than acquiring a
new protection claim.

Output is the ordered combined PTY stream, including terminal echo and any
overlapping background output; stdout and stderr are not separate pipes. A
persistent raw pane tap and independent collector retain framed command bytes
outside tmux history. Text responses normalize PTY newlines, remove terminal
control sequences, and replace invalid UTF-8. Use the returned `next_offset`
for the next read: offsets and `bytes_consumed` refer to raw retained bytes,
while `limit` bounds UTF-8 response text. A budget too small for the next whole
Unicode character is rejected. Reads default to 64 KiB and have a 1 MiB maximum;
`has_more`, `truncated`, `output_incomplete`, and `normalization` describe the
result. Synchronous exec returns the first page and the same continuation fields.

Stored output defaults to 256 MiB per job, configured by
`runtime.max_output_bytes` (1 byte through 1 TiB). A hard output-limit breach
terminates the verified pane's foreground process group with SIGKILL and reports
`failed` / `output_limit_exceeded`, preserving partial output. If the shell itself
is the foreground group, that guard can end the pane. This hard storage guard is
separate from ordinary cancellation. Disk failures produce explicit storage
errors or failed jobs rather than successful complete output. Shell adapters use
the platform's `/bin/cat`, `/bin/mv`, `/bin/ps`, and `/bin/kill` utilities.

Host-owned job metadata, raw output, lifecycle hooks, and controller logs live in
the owner-only `/tmp/taimux-state-<uid>/agents/<namespace-hash>/<session-id>/`
tree, which registered sandbox policies exclude from writes even with writable
`/tmp`. Completion and script exchange for protected sessions stay inside their
existing policy-local runtime directory. Controllers stop when their session
ends; confirmed job results survive session termination and name reuse.
Completed results are retained without automatic pruning. To remove retained
results explicitly, stop the corresponding session/controller first and remove
only that immutable session's runtime directory; keep live-job resources intact.

MCP advertises the same five `taimux_job_submit/status/output/wait/cancel` operations.
For example, a CLI-submitted ID can be resumed with
`{"name":"taimux_job_output","arguments":{"job_id":"<job-id>","offset":0,"limit":65536}}`.
`taimux_send` accepts either `keys` or `text`, plus `enter` and optional `job_id`.
`taimux_mouse` accepts the same owning `job_id`. There are 16 ordinary MCP
execution slots and four reserved status/cancel/kill slots; overload returns
`server_busy` without an unbounded queue. Ping and `notifications/cancelled`
remain independent of ordinary tool execution. A cancellation notification uses
`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":42}}`.
EOF cancels observations and joins request workers; it leaves accepted jobs alive.

Input modes, regular expressions, and numeric/render limits are validated before
terminal actions. Observation durations are capped at 24 hours; mouse scroll
actions at 1,000 ticks; screenshot scale in `[0.25, 4]`, font size in `[6, 48]`
points, and raster allocation at 16 megapixels. Literal mode protects tmux option
parsing: use `--text` rather than passing tmux's `-l` flag through the named-key
list.

## Opt-In Flight Recorder (`--record`, `log`, `replay`)

```bash
# Start a session with opt-in flight recording (100ms differential PNG sampler + events.jsonl)
taimux start dev --record
taimux start dev --record --format json   # includes recording_run_id and recording_dir

# Inspect the chronological timeline of recorded actions and differential frames
taimux log dev
taimux log dev --format json
taimux log dev --run <run_id>             # inspect a retained earlier run

# Export a self-contained HTML replay player with real-time elapsed_ms delta scheduling (1x/2x/4x)
taimux replay dev --html /tmp/dev-replay.html
taimux replay dev --run <run_id> --html /tmp/dev-earlier.html

# Or generate a unique export in the OS temporary directory and print its path
taimux replay dev
```

Each recorded start (via CLI `--record` or `.taimux.yaml` `recording.enabled: true` in either CLI or MCP) allocates an exclusive, owner-only (`0700`/`0600`) run directory at `<output_dir>/runs/<run_id>/` (default: `.taimux/recordings/runs/<run_id>/`), containing `meta.json`, `events.jsonl`, `checkpoint.json`, and `frames/`, and atomically updates `<output_dir>/index.json` keyed by namespace (`--socket`) and session name. Session names are metadata only; restarting or reusing a name always allocates a new run and preserves prior histories. Both `taimux start --format json` and MCP `taimux_start` return `recording_run_id` and `recording_dir`.

Recording initialization is transactional: if the recording directory, writer, or background sampler cannot initialize, `start` fails explicitly and cleans up only the newly created session and partial run without touching prior data. An unrecorded session that reuses a previous session name never attaches to or appends to historical runs.

Commits are serialized across processes with a run-scoped advisory file lock (`flock`) on a local filesystem, publishing immutable PNG frames before syncing events and updating `checkpoint.json`. If the recording filesystem does not support advisory locking or a storage error occurs after startup, the error is reported explicitly (`recording_error` in JSON/MCP output and a stderr warning in CLI text mode) without discarding the real terminal action outcome.

`log` and `replay` use the active session's immutable recording binding when available; otherwise they resolve the latest run for that session name in the selected namespace (`--socket`). Pass `--run <run_id>` to inspect or export a retained earlier run, and `--record-dir <output_dir>` for a custom root. Legacy `<output_dir>/<name>/` recordings remain readable through a validated read-only compatibility path for simple single-component names and are never modified or reused.

Standalone HTML exports embed frames and timeline data as HTML-escaped JSON rendered strictly as DOM text with an offline Content-Security-Policy (no external assets, and recorded HTML or script-like strings remain inert text). Both legacy and new-layout recordings export to usable self-contained HTML. Without `--html`, replay creates an owner-only `taimux-replay-*.html` file in the OS temporary directory and prints its path without modifying the source recording or prior exports; if the temporary directory is inside the recording, pass an external `--html <path>`.

## Model Context Protocol (MCP) Server (`taimux mcp`)

`taimux` includes a built-in stdio MCP server (`taimux mcp`) for MCP-native coding harnesses:

```json
{
  "mcpServers": {
    "taimux": {
      "command": "taimux",
      "args": ["mcp"]
    }
  }
}
```

### Exposed MCP Tools

| Tool Name | Required Args | Optional Args | Description |
| :--- | :--- | :--- | :--- |
| `taimux_start` | `name` | `cols`, `rows`, `command`, `workdir`, `keep`, `sandbox`, `containment`, `engine`, `image` | Starts an isolated session with `window-size manual` (`keep: true` enables `remain-on-exit`; `containment`: `native` default or `full`; subject to host policy ceiling `mcp.allow_image_override` and `mcp.require_watcher`). |
| `taimux_list` | *(none)* | *(none)* | Lists active sessions on the isolated `taimux` socket. |
| `taimux_resize` | `name`, `cols`, `rows` | *(none)* | Resizes an active session's locked manual viewport dimensions while keeping `window-size manual`. |
| `taimux_kill` | *(none)* | `name`, `all` | Terminates a specific session or all sessions (`all: true` requires host `mcp.allow_kill_all: true`). |
| `taimux_exec` | `name`, `command` | `timeout_ms`, `kill_on_timeout` | Runs a shell command synchronously and returns isolated output + exit code. |
| `taimux_send` | `name`, either `keys` or `text` | `enter`, `enter_delay`, `job_id`, `settle_ms`, `wait_for`, `wait_for_new`, `wait_for_gone`, `timeout_ms`, `scrollback`, `styles`, `max_bytes`, `screenshot`, `ruler`, `region`, `scale` | Injects keys or literal text (with optional `enter_delay` pause before Enter), waits for settle/regex/disappearance, and optionally returns an `image/png` block. |
| `taimux_mouse` | `name`, either (`col` and `row`) or `match` | `action`, `button`, `job_id`, `match_index`, `offset_col`, `offset_row`, `to_col`, `to_row`, `scroll_direction`, `scroll_lines`, `settle_ms`, `wait_for`, `wait_for_new`, `wait_for_gone`, `timeout_ms`, `scrollback`, `styles`, `max_bytes`, `screenshot`, `ruler`, `region`, `scale` | Dispatches SGR 1006 coordinate or regex-matched mouse actions (`click`, `double_click`, `drag`, `scroll`) with optional `image/png` block. |
| `taimux_wait` | `name` | `for_ms`, `settle_ms`, `wait_for`, `wait_for_new`, `wait_for_gone`, `timeout_ms`, `scrollback`, `styles`, `max_bytes`, `screenshot`, `ruler`, `region`, `scale` | Pauses for `for_ms` and/or waits for terminal settle or regex appearance/disappearance conditions. |
| `taimux_capture` | `name` | `settle_ms`, `wait_for`, `wait_for_new`, `wait_for_gone`, `timeout_ms`, `scrollback`, `styles`, `max_bytes`, `cursor`, `trim`, `screenshot`, `ruler`, `region`, `scale` | Returns viewport JSON metadata (`cursor_x`, `cursor_y`, `cursor_visible`, optional scrollback, styles, pagination `cursor`, text-level `region` crop, and `trim`) + optional base64 `image/png` content block. |
| `taimux_job_submit` | `name`, `command` | — | Accepts a durable command and returns its job ID. |
| `taimux_job_status` | `job_id` | — | Returns lifecycle and nullable final exit status. |
| `taimux_job_output` | `job_id` | `offset`, `limit` | Reads normalized UTF-8 output with raw-byte continuation offsets. |
| `taimux_job_wait` | `job_id` | `timeout_ms` | Observes completion without owning execution. |
| `taimux_job_cancel` | `job_id` | — | Requests interruption and verifies its result. |

## Configuration (`.taimux.yaml` / `.taimux.yml` & `$XDG_CONFIG_HOME/taimux/config.yaml`)

Global defaults load from `$XDG_CONFIG_HOME/taimux/config.yaml` (defaulting to `~/.config/taimux/config.yaml`). Project-level `.taimux.yaml` / `.taimux.yml` files are **ignored by default** with a stderr notice until the directory is explicitly trusted via `taimux trust <dir>`. Even in trusted directories, `tmux.binary` and `sandbox.custom_command` are rejected (`policy_violation`), and sandbox/MCP settings can only tighten global defaults.

```yaml
tmux:
  binary: "" # Global config or --tmux-bin only (forbidden in project .taimux.yaml)
  socket: "taimux"

viewport:
  cols: 120
  rows: 36

sandbox:
  enabled: false
  containment: native # native (default) or full (dedicated Linux container; requires enabled: true)
  engine: auto # auto, podman, or docker (used only when containment: full)
  image: "" # Optional Linux OCI image with tmux and shell (falls back to docker_image)
  docker_image: "alpine:latest"
  driver: auto # auto (seatbelt on macOS, bwrap on Linux), seatbelt, bwrap; docker/custom/none fail closed when enabled
  custom_command: [] # Global config only (rejected when sandbox.enabled: true)
  allow_network: true
  writable_paths:
    - "."
    - "/tmp"

screenshot:
  font: "" # Auto-discovers installed Nerd Fonts, falling back to embedded symbols
  font_size: 14
  show_cursor: true
  ruler: false
  theme: "dracula"
  output_dir: "/tmp/taimux-shots"

recording:
  enabled: false
  output_dir: ".taimux/recordings"
  interval_ms: 100

runtime:
  max_output_bytes: 268435456 # 256 MiB per durable job

mcp:
  allow_image_override: false # Global config opt-in for taimux_start image overrides
  allow_kill_all: false # Global config opt-in for taimux_kill all: true
  require_watcher: false # Enforce --require-watcher on sessions started via MCP
```

### Environment Variables

- `XDG_CONFIG_HOME` — overrides `~/.config` for `taimux/config.yaml` and `taimux/trusted.json`.
- `XDG_STATE_HOME` — overrides `~/.local/state` for the user-level flight recording run index.
- `TAIMUX_BINARY_PATH` — overrides the resolved binary path in the `npm` wrapper (`npm/taimux/bin/taimux.js`).
- `TAIMUX_CONFORMANCE_ENGINE`, `TAIMUX_CONFORMANCE_IMAGE` — select container engine (`podman` or `docker`) and image when running live full-containment conformance tests.

## Protected sessions and server routing

Sandboxing applies to the complete tmux server and its descendants. Server commands such as `run-shell` and `new-window` cannot bypass the session's filesystem/network policy. Protected sessions cannot connect to less restricted local tmux control sockets.

| Backend | Protected-server support |
| :--- | :--- |
| macOS Seatbelt (`auto` on macOS) | Supports `allow_network: true` and `false`; Unix control access is reserved for host clients; confined descendants cannot connect back to the server. |
| Linux Bubblewrap (`auto` on Linux) | Requires `allow_network: false`, user/PID/network namespaces, and seccomp support. Private runtime views and an inherited socket filter also block foreign pathname Unix sockets, including connectionless datagrams exposed through workspace mounts. |
| Legacy native `driver: docker` | Fails closed: pane-only native Docker containers are not treated as protected servers. Use opt-in `sandbox.containment: full` with `sandbox.engine: docker` (verified on Linux) below instead. |
| `custom`, `none`, or an empty driver | Rejected when sandboxing is enabled. Use `sandbox.enabled: false` for explicitly unrestricted sessions. |

On Linux, configure the network policy before starting a protected session:

```yaml
sandbox:
  enabled: true
  driver: auto
  allow_network: false
  writable_paths:
    - "."
    - "/tmp"
```

A missing backend, unsupported configuration, or failed confinement setup returns an error without starting an unrestricted replacement. Bubblewrap's temporary directories are private views; explicitly selected workspace directories remain accessible. Protected shell execution uses a session-local completion channel so pane processes do not need access to an unrestricted server.

`--socket` selects a logical namespace. Unrestricted sessions use its conventional tmux socket; each protected session has a separate endpoint. Use `taimux ls`, `attach`, `capture`, and `kill` (or MCP equivalents) to address all sessions. Raw `tmux -L taimux` only lists the conventional server. `kill --all` operates on the selected namespace and leaves other namespaces and personal tmux untouched.

Session JSON includes an immutable `id`, `execution_mode` (`native` or `full`), `cleanup_scope`, `protection` (`protected`, `unrestricted`, or `legacy_unverified`), and `policy_version`. `taimux doctor --format json` distinguishes native backend installation (`sandbox_available`) and native complete-server support (`sandbox_supported`, `native_cleanup_scope`) from verified full containment support (`full_containment_engine`, `full_containment_supported`, `full_containment_reason`, `full_containment_cleanup_scope`). Sessions created by older versions have unverified protection; restart them to obtain the corrected boundary. Attaching a watcher does not upgrade a legacy sandbox.

### Native vs. full containment

| Mode | Execution Boundary | Cleanup Scope (`cleanup_scope`) | Daemon-Inclusive Teardown |
| :--- | :--- | :--- | :--- |
| `native` (default, macOS Seatbelt) | Host macOS `sandbox-exec` server | `inherited_os_session` | Covers tracked inherited OS sessions and ordinary reparented children; descendants that call `setsid()` retain sandbox restrictions but are outside termination scope. |
| `native` (default, Linux Bubblewrap) | Host Linux `bwrap` user/PID/net namespace | `pid_namespace` | PID namespace teardown covers descendants inside the namespace. |
| `native` (unrestricted) | Host tmux server (`sandbox.enabled: false`) | `process_tree` | Best-effort tracked process tree cleanup. |
| `full` (opt-in) | Dedicated Linux container per session | `dedicated_container` | Verified whole-environment teardown including double-fork/`setsid()` daemons and detached streams. |

Full containment is opt-in via `sandbox.containment: full` (requiring `sandbox.enabled: true`), CLI `--containment full --sandbox`, or MCP `taimux_start` (`"containment": "full", "sandbox": true`). Full requests never fall back to native or unrestricted execution; unverified engine/platform/policy combinations fail explicitly.

#### Workspace, runtime, and recording path mapping (full containment)

- **Workspace**: The session's `workdir` is bind-mounted at `/workspace` inside the container (`rw` if covered by `writable_paths`, `ro` otherwise). Additional explicitly permitted paths outside `workdir` (excluding host `/tmp`, `/run`, `/var/run`, host engine sockets, and host state directories) are mounted under `/writable/<n>`.
- **Private runtime storage**: Container `/tmp` and `/run/taimux` (tmux control socket `/run/taimux/tmux.sock` and stateful exec wrapper/completion channels) are private per-container `tmpfs` mounts. The host registry (`/tmp/taimux-state-<uid>`) and host runtime directories are never mounted into the container.
- **Screenshots & recordings**: Capture text/ANSI is fetched over the container transport, while PNG rasterization, screenshot output, and flight recording storage (`events.jsonl` and `frames/`) remain on the host.
- **Linux image setup**: Build the included Linux image recipe with `podman build -t localhost/taimux-sandbox:latest -f containers/Containerfile containers` and set `sandbox.image: localhost/taimux-sandbox:latest`.
- **Interactive & watch attachment**: Interactive `taimux attach` uses a runtime-backed PTY with `-f ignore-size` and restores host terminal state on exit or cancellation. `taimux attach -w` runs a host-owned read-only terminal proxy: ordinary typing is dropped on the host, `Ctrl+B d` detaches only that viewer, and `Ctrl+K` (including after `Ctrl+B` or `Escape`) invokes host-owned teardown for the captured immutable container ID without executing any host helper from inside the container. If the container runtime is unreachable during emergency teardown, the watch command exits non-zero, reports the target session and container ID, and retains the ownership record for later reconciliation.
- **Recovery & reconciliation**: Run `taimux doctor` (or `taimux doctor --format json`) to inspect `reconcile_issues` for any unconfirmed teardowns, runtime outages, context mismatches, or stale records. If a container runtime or VM was temporarily unavailable, restore it (e.g. `podman machine start`) and re-run `taimux kill <name>` to confirm termination and clear the record. Recovery never downgrades full sessions to native execution and never touches unrelated containers or namespaces.

#### Full-containment support matrix

| Engine | Host OS | Policy (`allow_network`) | Status | Notes |
| :--- | :--- | :--- | :--- | :--- |
| `podman` | macOS (`darwin`) | `false` / `true` | **Enabled (verified)** | Verified via live Podman macOS VM (`applehv`) conformance: read-only rootfs, private `/tmp` & `/run/taimux`, VirtioFS host-socket denial, interactive/watch PTY proxy, and double-fork/`setsid()` daemon teardown. |
| `podman` | Linux (`linux`) | `false` / `true` | **Enabled (verified)** | Verified via live Linux conformance (`ubuntu-latest` CI): read-only rootfs, private `/tmp` & `/run/taimux`, pre-launch workspace Unix-socket masking, interactive/watch PTY proxy, and double-fork/`setsid()` daemon teardown. |
| `docker` | Linux (`linux`) | `false` / `true` | **Enabled (verified)** | Verified via live Linux conformance (`ubuntu-latest` CI): read-only rootfs, private `/tmp` & `/run/taimux`, pre-launch workspace Unix-socket masking, interactive/watch PTY proxy, and double-fork/`setsid()` daemon teardown. |
| `docker` | macOS (`darwin`) | `false` / `true` | **Disabled (unverified)** | Disabled in the capability gate until verified by a local macOS Docker conformance run. |

Owner-only registry metadata lives under `/tmp/taimux-state-<uid>` (resolved to its canonical path). This fixed control location lets every protected session exclude host control metadata, even when temporary-directory writes are allowed. Registry corruption or endpoint/process identity mismatch fails explicitly instead of redirecting requests to another server. Host control uses a socket hard link in protected state, rather than trusting a pathname writable by the pane. Bound clients also disable automatic server creation, so a server dying during a request cannot trigger an unrestricted replacement. Session control sockets are pinned to their original filesystem identity, and watch termination uses the identity captured at attachment so reusing a display name cannot redirect a stale watcher.

Watchers use an internal grouped tmux session sharing the original panes, with independent prefix options and a persistent default watch key table. Those internal views are omitted from `ls` and removed when no longer needed. This keeps Ctrl+K active after Ctrl+B/Escape without changing interactive session bindings.

Native macOS cleanup covers tracked processes in inherited OS sessions, including ordinary reparented children. A descendant that creates a new OS session outside tracked ownership is outside the native termination guarantee and retains its inherited sandbox restrictions. Native Seatbelt remains the default; for verified daemon-inclusive teardown, opt into full container containment (`--sandbox --containment full`) as documented above. Restart protected sessions created by earlier development builds to populate the new process-ownership metadata.

## Development checks

Run `go test ./...`, `go test -race ./...`, and `go vet ./...` with Go 1.26+, tmux, and Python 3 installed. Native security tests also require Seatbelt on macOS or Bubblewrap with namespace/seccomp support on Linux, plus permission to create Unix sockets and PTYs. For live full-containment conformance tests on Linux (also run in `.github/workflows/security.yml` `linux-containment`), build `containers/Containerfile` and set `TAIMUX_CONFORMANCE_ENGINE` (`podman` or `docker`) and `TAIMUX_CONFORMANCE_IMAGE`. The tests use isolated session namespaces and disposable files.
