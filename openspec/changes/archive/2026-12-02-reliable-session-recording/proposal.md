# Proposal

## Why

The review reproduced sibling recording deletion from a session named `/`, duplicate sequence numbers across independent writers, and executable markup in exported HTML. Recording initialization and action logging also live in CLI handlers, so MCP bypasses recording behavior.

## What Changes

- Allocate opaque recording run IDs below a verified recording root, preserve previous runs, and reject unsafe filesystem traversal or symlink redirection before any destructive operation.
- Serialize event/frame commits across processes and recover interrupted writes without duplicate sequence numbers or frame replacement.
- Move recording initialization and action hooks into the shared application service so CLI and MCP produce equivalent timelines.
- Encode replay data safely and render all recorded text as text, never executable HTML.
- Keep `log <name>` and `replay <name>` resolving the latest run, with explicit selection of older run IDs and read-only compatibility for legacy recordings.
- **BREAKING**: New recordings use run-specific directories instead of deleting and replacing `<output_dir>/<session>`; scripts relying on the old writable layout must use returned metadata or run IDs.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `session-recording`: Safe run storage, ordered durable writes, transport-independent actions, and inert HTML export.
- `sandbox-and-config`: Honor recording configuration consistently through the shared service and report recording startup failures.

## Impact

Touches `internal/recorder`, CLI recording helpers and log/replay commands, MCP service integration, recording configuration, and regression tests. Safety fixes and interprocess writer locking can ship independently; full CLI/MCP parity consumes the service hooks from `durable-agent-runtime`. Rendering keeps using the existing rasterizer and later benefits from `accurate-terminal-capture` without changing recording semantics.
