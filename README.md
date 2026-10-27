# taimux

`taimux` is an agent-ergonomic terminal multiplexer CLI and MCP server built in Go that wraps an isolated `tmux` server (`-L taimux`) with deterministic viewport sizing, synchronous command execution, TUI settle detection, fast native Go PNG screenshots with Nerd Font support, human watch mode with an emergency kill switch, and config-driven sandboxing.

## Requirements

- `tmux >= 3.2` in `$PATH` (or configured via `.taimux.yaml`)

## Installation

```bash
# Run directly via npx (zero postinstall scripts; resolves @taimux/cli-<os>-<arch> via optionalDependencies)
npx -y taimux doctor

# Install globally via npm / pnpm / bun
npm install -g taimux

# Install via Homebrew (macOS & Linux)
brew install taimux/tap/taimux

# Or build from source with Go 1.26+
go build -o taimux ./cmd/taimux
```

## Session Management & Human Oversight Commands

```bash
# Verify tmux installation, discovered Nerd Fonts, and sandbox driver
taimux doctor

# Start a new isolated session with locked manual viewport dimensions (120x36 default)
taimux start dev --cols 120 --rows 36

# List active sessions (text table or JSON)
taimux ls
taimux ls --format json

# Attach interactively as a human
taimux attach dev

# Attach in read-only, size-locked WATCH mode with status HUD and Ctrl+K emergency kill switch
# Ctrl+K stops this session and its tracked processes within the backend's cleanup scope.
# Ctrl+B then d only detaches.
# Interactive clients keep their normal Ctrl+K behavior.
taimux attach -w dev

# Terminate a specific session or all taimux sessions
taimux kill dev
taimux kill --all
```

## Agent Interaction Commands (`exec`, `send`, `click`, `scroll`, `wait`, `capture`)

```bash
# Execute a synchronous command in the stateful shell (preserves env vars & cwd, returns exact exit code)
taimux exec dev "export FOO=bar && go test ./..."
taimux exec dev "echo \$FOO" --format json

# Send interactive keystrokes to a TUI or REPL and wait for the screen to settle or match a pattern
taimux send dev "Down" "Down" "Enter" --settle 250ms
taimux send dev "2 + 2" --enter --wait-for "^>>> " --timeout 5s
taimux send dev "next question" --enter --wait-for-new "And now\\?" --timeout 10s

# Click, double-click, or drag at 0-based (col, row) coordinates shown by --ruler (SGR 1006 mouse events)
taimux click dev 24 8 --settle 200ms
taimux click dev 24 8 --button right --double --screenshot /tmp/dev-click.png
taimux click dev 10 5 --drag-to 30,5 --settle 200ms

# Scroll the mouse wheel up or down at 0-based (col, row) coordinates
taimux scroll dev 15 10 down --lines 3 --settle 150ms

# Pause intentionally or wait for terminal settle / regex conditions
taimux wait dev --for 2s --settle 250ms

# Capture the current visible viewport state (plain text or structured JSON with cursor coordinates, scrollback, styles, and region/scaled screenshots)
taimux capture dev
taimux capture dev --scrollback 100 --styles --format json
taimux capture dev --screenshot /tmp/dev.png --ruler
taimux capture dev --screenshot /tmp/dialog.png --region 10,5,40,12 --scale 2
```

## Opt-In Flight Recorder (`--record`, `log`, `replay`)

```bash
# Start a session with opt-in flight recording (100ms differential PNG sampler + events.jsonl)
taimux start dev --record

# Inspect the chronological timeline of recorded actions and differential frames
taimux log dev
taimux log dev --format json

# Export a self-contained HTML replay player with real-time elapsed_ms delta scheduling (1x/2x/4x)
taimux replay dev --html /tmp/dev-replay.html

# Or generate a unique export in the OS temporary directory and print its path
taimux replay dev
```

Each recorded start creates a new directory at
`<output_dir>/runs/<run_id>/` (default: `.taimux/recordings/runs/<run_id>/`),
containing `meta.json`, `events.jsonl`, and `frames/`. Session names are metadata;
reusing a name preserves previous recordings. Recordings are retained until you
remove them explicitly, so plan for disk usage during long recording sessions.

`log` and `replay` use the active session's assigned recording when available;
otherwise they find the latest recording for that name. Use
`--record-dir <output_dir>` when looking up history in a custom root.
Legacy `<output_dir>/<name>/` recordings
remain readable for simple session names; new sessions never reuse them.

Without `--html`, replay creates an owner-only `taimux-replay-*.html` file in the
OS temporary directory and prints its path. Each export gets a new file; the
source recording and earlier exports are preserved. If the temporary directory
is inside the recording, select an external destination with `--html` instead.
An explicit `--html <path>` writes to that destination and replaces an existing
file there.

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
| `taimux_start` | `name` | `cols`, `rows`, `command`, `workdir` | Starts an isolated session with `window-size manual`. |
| `taimux_list` | *(none)* | *(none)* | Lists active sessions on the isolated `taimux` socket. |
| `taimux_kill` | *(none)* | `name`, `all` | Terminates a specific session or all sessions. |
| `taimux_exec` | `name`, `command` | `timeout_ms`, `kill_on_timeout` | Runs a shell command synchronously and returns isolated output + exit code. |
| `taimux_send` | `name`, `keys` | `enter`, `settle_ms`, `wait_for`, `wait_for_new`, `timeout_ms`, `scrollback`, `styles`, `screenshot`, `ruler`, `region`, `scale` | Injects TUI/REPL keystrokes, waits for settle/regex, and optionally returns an `image/png` block. |
| `taimux_mouse` | `name`, `col`, `row` | `action`, `button`, `to_col`, `to_row`, `scroll_direction`, `scroll_lines`, `settle_ms`, `wait_for`, `wait_for_new`, `timeout_ms`, `scrollback`, `styles`, `screenshot`, `ruler`, `region`, `scale` | Dispatches SGR 1006 coordinate mouse actions (`click`, `double_click`, `drag`, `scroll`) with optional `image/png` block. |
| `taimux_wait` | `name` | `for_ms`, `settle_ms`, `wait_for`, `wait_for_new`, `timeout_ms`, `scrollback`, `styles`, `screenshot`, `ruler`, `region`, `scale` | Pauses for `for_ms` and/or waits for terminal settle or regex conditions. |
| `taimux_capture` | `name` | `settle_ms`, `wait_for`, `wait_for_new`, `timeout_ms`, `scrollback`, `styles`, `screenshot`, `ruler`, `region`, `scale` | Returns viewport JSON metadata (plus optional scrollback & style spans) + optional base64 `image/png` content block. |

## Configuration (`.taimux.yaml` / `~/.config/taimux/config.yaml`)

```yaml
tmux:
  socket: "taimux"

viewport:
  cols: 120
  rows: 36

sandbox:
  enabled: false
  driver: auto # auto (seatbelt on macOS, bwrap on Linux), seatbelt, bwrap, docker, custom, none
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
```

## Protected sessions and server routing

Sandboxing applies to the complete tmux server and its descendants. Server commands such as `run-shell` and `new-window` cannot bypass the session's filesystem/network policy. Protected sessions cannot connect to less restricted local tmux control sockets.

| Backend | Protected-server support |
| :--- | :--- |
| macOS Seatbelt (`auto` on macOS) | Supports `allow_network: true` and `false`; Unix control access is reserved for host clients; confined descendants cannot connect back to the server. |
| Linux Bubblewrap (`auto` on Linux) | Requires `allow_network: false`, user/PID/network namespaces, and seccomp support. Private runtime views and an inherited socket filter also block foreign pathname Unix sockets, including connectionless datagrams exposed through workspace mounts. |
| Docker | Fails closed: a verified complete-server image and isolated host-control transport are not yet available. Pane-only containers are not treated as protected servers. |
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

Session JSON includes an immutable `id`, `protection`, and `policy_version`. Protection is `protected`, `unrestricted`, or `legacy_unverified`. `taimux doctor --format json` distinguishes backend installation (`sandbox_available`) from complete-server support (`sandbox_supported`, with `sandbox_reason`) and reports session protection. Sessions created by older versions have unverified protection; restart them to obtain the corrected boundary. Attaching a watcher does not upgrade a legacy sandbox.

Owner-only registry metadata lives under `/tmp/taimux-state-<uid>` (resolved to its canonical path). This fixed control location lets every protected session exclude host control metadata, even when temporary-directory writes are allowed. Registry corruption or endpoint/process identity mismatch fails explicitly instead of redirecting requests to another server. Host control uses a socket hard link in protected state, rather than trusting a pathname writable by the pane. Bound clients also disable automatic server creation, so a server dying during a request cannot trigger an unrestricted replacement. Session control sockets are pinned to their original filesystem identity, and watch termination uses the identity captured at attachment so reusing a display name cannot redirect a stale watcher.

Watchers use an internal grouped tmux session sharing the original panes, with independent prefix options and a persistent default watch key table. Those internal views are omitted from `ls` and removed when no longer needed. This keeps Ctrl+K active after Ctrl+B/Escape without changing interactive session bindings.

Native macOS cleanup covers tracked processes in inherited OS sessions, including ordinary reparented children. A descendant that creates a new OS session outside tracked ownership is outside the termination guarantee and retains its inherited sandbox restrictions. Native Seatbelt remains the default; verified full daemon cleanup is planned as a separate opt-in container/VM mode and is currently unavailable. Restart protected sessions created by earlier development builds to populate the new process-ownership metadata.

## Development checks

Run `go test ./...` and `go vet ./...` with Go 1.26+, tmux, and Python 3 installed. Native security tests also require Seatbelt on macOS or Bubblewrap with namespace/seccomp support on Linux, plus permission to create Unix sockets and PTYs. The tests use isolated session namespaces and disposable files. `.github/workflows/security.yml` runs these checks on macOS and Ubuntu.
