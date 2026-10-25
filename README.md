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

# Or build from source with Go 1.24+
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
```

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
