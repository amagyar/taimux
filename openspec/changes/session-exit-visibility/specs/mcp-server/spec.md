# Spec Delta

## ADDED Requirements

### Requirement: MCP support for keep-on-exit and session_ended diagnostics
The MCP server SHALL accept an optional boolean `keep` argument on `taimux_start`, include `pane_dead` and `exit_code` in `taimux_list` and `taimux_capture` structured outputs when a pane has exited, and surface `session_ended` errors consistently across `taimux_send`, `taimux_mouse`, `taimux_wait`, and `taimux_capture`.

#### Scenario: Starting a kept session via MCP
- **WHEN** an MCP client invokes `taimux_start` with `name: "app"`, `cmd: "sh -c 'exit 5'"`, and `keep: true`
- **THEN** the session is created with `remain-on-exit` enabled and subsequent `taimux_capture` returns `pane_dead: true` and `exit_code: 5` after the command exits

#### Scenario: MCP send against a dead pane returns session_ended
- **WHEN** an MCP client invokes `taimux_send` on a session whose pane has exited with status `5`
- **THEN** the tool returns an error with code `session_ended` identifying exit status `5`
