# Spec Delta

## MODIFIED Requirements

### Requirement: Stdio MCP server exposing terminal tools
The system SHALL provide a `taimux mcp` subcommand that speaks the Model Context Protocol over standard input/output and registers tools for session lifecycle (`taimux_start`, `taimux_list`, `taimux_kill`, `taimux_resize`), command execution (`taimux_exec`), TUI keystroke, mouse, and synchronization (`taimux_send`, `taimux_mouse`, `taimux_wait`), and screen inspection (`taimux_capture` with optional `scrollback`, `styles`, `region`, `scale`, and `wait_for_new`).

#### Scenario: MCP client lists available tools
- **WHEN** an MCP client connects to `taimux mcp` and sends a `tools/list` request
- **THEN** the server responds with tool definitions and JSON schemas for `taimux_start`, `taimux_list`, `taimux_kill`, `taimux_resize`, `taimux_exec`, `taimux_send`, `taimux_mouse`, `taimux_wait`, and `taimux_capture`

#### Scenario: Agent resizes a session via MCP
- **WHEN** an MCP client invokes `taimux_resize` with `name`, `cols: 80`, and `rows: 24` on an active session
- **THEN** the session viewport resizes to 80x24 while preserving `window-size manual` and the response returns the updated geometry

#### Scenario: Agent invokes mouse click with screenshot via MCP
- **WHEN** an MCP client invokes `taimux_mouse` with `action: "click"`, `col: 12`, `row: 4`, and `screenshot: true` on an active session
- **THEN** the server dispatches the SGR mouse click at `(12, 4)` and returns both a structured text content block and a base64 `image/png` content block

#### Scenario: Agent invokes taimux_capture with styles and region via MCP
- **WHEN** an MCP client invokes `taimux_capture` with `styles: true`, `screenshot: true`, and `region: "0,0,40,10"`
- **THEN** the server returns styled text spans in the JSON metadata block and a cropped `40x10` cell region PNG in the `image/png` content block
