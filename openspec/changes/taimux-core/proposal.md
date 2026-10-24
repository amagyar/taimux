# Proposal

## Why

AI coding agents and harnesses struggle when interacting directly with raw `tmux` because `send-keys` is asynchronous with no completion or exit-code signal, `capture-pane` dumps unframed scrollback noise, human viewers attaching to inspect progress accidentally resize panes or inject stray keystrokes, and external screenshot tools like `freeze` take several seconds on large screens while missing local Nerd Font glyphs. `taimux` provides an agent-ergonomic CLI and MCP server in Go that wraps an isolated `tmux` server with deterministic command execution, TUI settle detection, sub-20ms native PNG screenshots with Nerd Font support, human watch mode with an emergency kill switch, and config-driven sandboxing.

## What Changes

- **Isolated `tmux` Session Lifecycle & Human Watch Mode**: Introduce `taimux start`, `ls`, `kill`, `attach`, and `doctor` managing sessions on an isolated `tmux -L taimux` socket with `window-size manual` locked viewports and a read-only watch mode (`taimux attach -w`) featuring a status HUD and panic-kill hotkey.
- **Deterministic Agent Execution & TUI Interaction**: Introduce `taimux exec` for synchronous shell command execution with zero-polling `tmux wait-for` signaling, isolated command output, and exit code capture, alongside `taimux send` and `taimux capture` for driving interactive TUIs/REPLs with `--settle` screen stability detection and `--wait-for` pattern matching.
- **Native Go Terminal Rasterizer**: Introduce a built-in, sub-20ms ANSI-to-PNG grid rasterizer featuring a 4-stage font/glyph pipeline (procedural box/block/braille/powerline drawing, local Nerd Font auto-discovery, embedded Symbols Nerd Font fallback, and OS fallback), synthetic cursor rendering, and an optional coordinate `--ruler`.
- **Config-Driven Policy & Sandboxing**: Introduce `.taimux.yaml` / `~/.config/taimux/config.yaml` support to configure default viewport geometry, font preferences, screenshot settings, and automatic session sandboxing (`seatbelt` on macOS, `bwrap` on Linux, `docker`, or custom wrappers).
- **Built-in MCP Server**: Introduce `taimux mcp` to expose all `taimux` session, execution, TUI interaction, and screenshot capabilities over stdio for MCP-compatible agent harnesses.

## Capabilities

### New Capabilities
- `session-management`: Isolated `tmux` server management, manual viewport sizing, session lifecycle (`start`, `ls`, `kill`, `doctor`), and human interactive/watch-only attachment (`attach`, `attach -w`) with emergency session termination.
- `agent-interaction`: Synchronous shell execution (`exec`) with exit code and output isolation, interactive TUI keystroke injection (`send`) with settle/regex waiting, and structured viewport state inspection (`capture`).
- `terminal-screenshot`: Native Go ANSI/VT cell grid to PNG rasterizer with procedural TUI primitives, local and embedded Nerd Font fallback, cursor highlighting, and coordinate ruler overlays.
- `sandbox-and-config`: Configuration file loading (`.taimux.yaml` and global config) and pluggable OS/container sandbox command wrapping (`seatbelt`, `bwrap`, `docker`, custom).
- `mcp-server`: Stdio Model Context Protocol (`taimux mcp`) server exposing `taimux` operations and returning structured text and image content blocks to agents.

### Modified Capabilities
<!-- None (greenfield project) -->

## Impact

- **Codebase**: Initializes a new Go module (`taimux`) with CLI command routing, `tmux` client abstraction, VT/ANSI screen parser and PNG rasterizer, sandbox drivers, config loader, and MCP stdio server.
- **External Dependencies**: Requires `tmux` (`>= 3.2`) in `$PATH` (or configured path); optional OS sandbox tools (`sandbox-exec` on macOS, `bwrap` on Linux, or `docker`) when sandboxing is enabled.
