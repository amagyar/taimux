# Proposal

## Why

While `taimux capture --screenshot --ruler` gives AI coding agents a coordinate grid (`col`, `row`) of the terminal viewport, agents currently have no way to click buttons, select panes/tabs, drag scrollbars, or scroll mouse-driven TUIs (such as BubbleTea, Ratatui, Textual, Neovim, Lazygit, or htop) using those coordinates. Adding coordinate-based SGR mouse interaction completes the visual feedback loop between `--ruler` screenshots and terminal manipulation.

## What Changes

- **CLI Mouse Click, Double-Click, & Drag (`taimux click`)**: Add `taimux click <name> <col> <row>` supporting `--button left|right|middle` (default `left`), `--double`, and `--drag-to <col>,<row>`, translating 0-based `--ruler` cell coordinates into 1-based SGR 1006 mouse escape sequences (`\x1b[<Cb;Cx;CyM` / `m`) with built-in `--settle`, `--wait-for`, `--timeout`, `--screenshot`, and `--ruler` flags.
- **CLI Mouse Wheel Scrolling (`taimux scroll`)**: Add `taimux scroll <name> <col> <row> <up|down>` supporting `--lines <n>` (default `3`) and post-scroll settle/pattern waiting and screenshot capture.
- **MCP Mouse Tool (`taimux_mouse`)**: Expose `taimux_mouse` in `taimux mcp` supporting `click`, `double_click`, `drag`, and `scroll` actions with optional screenshot content blocks.

## Capabilities

### New Capabilities
<!-- None -->

### Modified Capabilities
- `agent-interaction`: Add coordinate-based SGR 1006 mouse interaction requirements (`click`, `double-click`, `drag`, and `scroll`) with viewport bounds validation and post-action settle/pattern waiting.
- `mcp-server`: Add `taimux_mouse` tool registration and execution to the stdio MCP server.

## Impact

- **Codebase**: Adds `internal/tmux/mouse.go` and `internal/tmux/mouse_test.go`, registers `click` and `scroll` subcommands in `cmd/taimux/main.go`, and registers `taimux_mouse` in `internal/mcp/server.go`.
- **External Dependencies**: None (uses native SGR 1006 escape sequences delivered via `tmux send-keys -l`).
