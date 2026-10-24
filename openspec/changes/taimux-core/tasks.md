# Tasks

## 1. Project Scaffolding & Configuration (`sandbox-and-config`)

- [ ] 1.1 Initialize the Go module (`go.mod`), CLI entrypoint (`cmd/taimux/main.go`), and package layout (`internal/config`, `internal/tmux`, `internal/sandbox`, `internal/render`, `internal/mcp`) and verify `go build ./cmd/taimux` succeeds.
- [ ] 1.2 Implement hierarchical YAML configuration loading in `internal/config` supporting `~/.config/taimux/config.yaml` (or `$XDG_CONFIG_HOME/taimux/config.yaml`), project-local `.taimux.yaml` overrides, and CLI flag overrides, and verify with unit tests in `internal/config/config_test.go`.
- [ ] 1.3 Implement the `SandboxDriver` interface and drivers (`auto`, `seatbelt`, `bwrap`, `docker`, `custom`, `none`) in `internal/sandbox`, enforcing `writable_paths` and `allow_network`, and verify with unit and OS-conditional sandbox execution tests in `internal/sandbox/sandbox_test.go`.

## 2. Isolated `tmux` Session Management & Human Watch Mode (`session-management`)

- [ ] 2.1 Implement the `tmux` binary resolver (`>= 3.2` version check) and isolated client (`-L taimux -f /dev/null`) in `internal/tmux` with session lifecycle methods (`Start`, `List`, `Kill`, `KillAll`) enforcing `window-size manual` and fixed `--cols` x `--rows` geometry, and verify with tests in `internal/tmux/session_test.go`.
- [ ] 2.2 Implement `taimux attach <name>` and read-only watch mode `taimux attach -w <name>` using `attach-session -r -f read-only,ignore-size`, a watch-mode status bar HUD, and the `Ctrl+K` emergency session kill binding, and verify with tests in `internal/tmux/watch_test.go`.
- [ ] 2.3 Wire the `start`, `ls`, `kill`, `attach`, and `doctor` CLI subcommands in `cmd/taimux` and document their usage in `README.md`, verifying `taimux doctor` and `taimux start/ls/kill` against the isolated `taimux` socket.

## 3. Agent Execution, Keystroke Injection & Screen Capture (`agent-interaction`)

- [ ] 3.1 Implement `taimux exec <name> "<command>"` in `internal/tmux/exec.go` using boundary markers and `tmux wait-for` channel signaling to capture isolated command output, propagate exact exit codes, and handle `--timeout` / `--kill-on-timeout`, and verify with integration tests in `internal/tmux/exec_test.go`.
- [ ] 3.2 Implement `taimux send <name> <keys...>` and the screen settle / regex waiter (`--settle`, `--wait-for`, `--timeout`) in `internal/tmux/send.go`, and verify keystroke delivery and settle stabilization with tests in `internal/tmux/send_test.go`.
- [ ] 3.3 Implement `taimux capture <name>` returning structured text or JSON (`session`, `cols`, `rows`, `cursor_x`, `cursor_y`, `foreground_command`, `text`, and optional `screenshot_path`), wire `exec`, `send`, and `capture` into `cmd/taimux`, update `README.md`, and verify CLI JSON/text outputs with tests.

## 4. Native Go ANSI-to-PNG Terminal Rasterizer (`terminal-screenshot`)

- [ ] 4.1 Implement the ANSI escape parser and 2D `CellGrid` state builder in `internal/render/ansi.go` supporting 16-color, 256-color, and 24-bit TrueColor attributes plus text styles (bold, dim, italic, underline, inverse), and verify with unit tests in `internal/render/ansi_test.go`.
- [ ] 4.2 Implement the 4-stage glyph and font pipeline in `internal/render/font.go` and `internal/render/primitives.go` (procedural box/block/braille/powerline drawing, local Nerd Font discovery in user/system font dirs, embedded monospace + `SymbolsNerdFontMono` fallback, and OS fallback) with glyph bitmap caching, and verify with unit tests in `internal/render/render_test.go`.
- [ ] 4.3 Implement PNG rasterization with synthetic cursor highlighting (`cursor_x`, `cursor_y`) and optional coordinate `--ruler` overlay in `internal/render/raster.go`, integrate `--screenshot` and `--ruler` flags into `taimux capture` and `taimux send`, and verify PNG generation and sub-50ms benchmark speed in `internal/render/raster_test.go`.

## 5. Built-in Stdio MCP Server (`mcp-server`)

- [ ] 5.1 Implement the `taimux mcp` stdio server in `internal/mcp` registering `taimux_start`, `taimux_list`, `taimux_kill`, `taimux_exec`, `taimux_send`, and `taimux_capture` tools, returning structured text and base64 `image/png` content blocks for screenshots, and verify with JSON-RPC request/response tests in `internal/mcp/server_test.go`.
- [ ] 5.2 Document the MCP server configuration and tool schemas in `README.md` and verify `taimux mcp` responds to `initialize` and `tools/list` over stdio.

## 6. End-to-End Integration Verification

- [ ] 6.1 Run an end-to-end integration test suite (`go test ./...`) covering full agent workflows (`start` -> `exec` stateful commands -> launch interactive TUI via `send` -> `capture --screenshot --ruler` -> `kill`) and verify all tests pass with zero leaked `tmux -L taimux` sessions.
