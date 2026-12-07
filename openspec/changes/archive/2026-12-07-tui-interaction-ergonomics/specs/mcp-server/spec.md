# Spec Delta

## ADDED Requirements

### Requirement: MCP support for TUI interaction ergonomics
The MCP server SHALL expose `enter_delay` on `taimux_send`, `wait_for_gone` on `taimux_send`, `taimux_mouse`, `taimux_wait`, and `taimux_capture`, `trim` and text-level `region` on `taimux_capture`, and regex-targeted clicking (`match`, `match_index`, `offset_col`, `offset_row`) on `taimux_mouse`.

#### Scenario: MCP send with enter_delay and wait_for_gone
- **WHEN** an MCP client invokes `taimux_send` with `text: "hello"`, `enter: true`, `enter_delay: "300ms"`, and `wait_for_gone: "Thinking\\.\\.\\."`
- **THEN** the server waits 300ms between text and Enter and blocks until `"Thinking..."` disappears from the viewport before returning

#### Scenario: MCP capture with trim and text-level region
- **WHEN** an MCP client invokes `taimux_capture` with `region: "0,0,80,36"` and `trim: true` (without `screenshot: true`)
- **THEN** the returned structured text is cropped to the 80x36 region with blank and border-only lines removed

#### Scenario: MCP mouse click targeted by regex match
- **WHEN** an MCP client invokes `taimux_mouse` with `action: "click"` and `match: "Ask anything\\.\\.\\."`
- **THEN** the server resolves the visible match coordinates and dispatches the SGR click without requiring explicit `col` and `row`
