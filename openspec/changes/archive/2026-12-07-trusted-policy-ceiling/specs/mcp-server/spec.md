# Spec Delta

## ADDED Requirements

### Requirement: Host policy ceiling for MCP tool arguments
The MCP server SHALL enforce host configuration as a policy ceiling that agent tool calls cannot weaken, returning `policy_violation` on violations. `taimux_start` SHALL reject disabling enabled sandboxing or downgrading containment (`full` to `native`) and allow containment changes only from `native` to `full`. Container `image` overrides and `taimux_kill` with `all: true` SHALL require explicit host opt-in (`mcp.allow_image_override` and `mcp.allow_kill_all`, defaulting to `false`).

#### Scenario: Agent cannot disable sandbox via taimux_start
- **WHEN** the MCP server runs with `sandbox.enabled: true` and an agent invokes `taimux_start` with `"sandbox": false`
- **THEN** the server rejects the call with error code `policy_violation` and does not start a session

#### Scenario: Agent cannot downgrade full containment to native
- **WHEN** the MCP server runs with `sandbox.enabled: true` and `sandbox.containment: "full"` and an agent invokes `taimux_start` with `"containment": "native"`
- **THEN** the server rejects the call with error code `policy_violation` and does not start a session

#### Scenario: Agent can tighten native containment to full
- **WHEN** the MCP server runs with `sandbox.enabled: true` and `sandbox.containment: "native"` and an agent invokes `taimux_start` with `"containment": "full"`
- **THEN** the server accepts the tightening request and routes it through normal full-containment validation

#### Scenario: Image override and kill-all are denied by default
- **WHEN** an agent invokes `taimux_start` with an explicit `image` or invokes `taimux_kill` with `"all": true` while the corresponding `mcp.allow_*` option is false (default)
- **THEN** the server rejects the call with error code `policy_violation`

#### Scenario: List and capture report session protection
- **WHEN** an agent invokes `taimux_list` or `taimux_capture` on an active session
- **THEN** the structured response includes the session's `protection` level (`protected`, `unrestricted`, or `legacy_unverified`)
