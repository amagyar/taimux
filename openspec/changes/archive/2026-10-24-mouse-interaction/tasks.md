# Tasks

## 1. SGR 1006 Mouse Protocol & `tmux` Client (`agent-interaction`)

- [x] 1.1 Implement SGR 1006 sequence encoding (`FormatSGRMouseSequences`), viewport bounds validation, and `Client.Mouse(ctx, MouseOptions)` supporting `click`, `double_click`, `drag`, and `scroll` (`up`/`down`) in `internal/tmux/mouse.go`, and verify with unit and live `tmux` tests in `internal/tmux/mouse_test.go`.

## 2. CLI Subcommands: `click` & `scroll` (`agent-interaction`)

- [x] 2.1 Wire `taimux click <name> <col> <row>` (`--button`, `--double`, `--drag-to`, `--settle`, `--wait-for`, `--timeout`, `--screenshot`, `--ruler`, `--format`) and `taimux scroll <name> <col> <row> <up|down>` (`--lines`, `--settle`, `--wait-for`, `--timeout`, `--screenshot`, `--ruler`, `--format`) in `cmd/taimux/main.go`, update `README.md`, and verify CLI execution and out-of-bounds error handling in `cmd/taimux/main_test.go`.

## 3. MCP Tool: `taimux_mouse` (`mcp-server`)

- [x] 3.1 Register and implement `taimux_mouse` in `internal/mcp/server.go` supporting `click`, `double_click`, `drag`, and `scroll` with optional base64 `image/png` screenshot content blocks, update `README.md`, and verify `tools/list` and `tools/call` for `taimux_mouse` in `internal/mcp/server_test.go`.
