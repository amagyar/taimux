# Proposal

## Why

After shipping 9 core capabilities and publishing `v0.1.0`, the codebase and documentation have accumulated minor drift (for example, `README.md` still contains a stale note stating full daemon cleanup is "currently unavailable"), inconsistent CLI/MCP ergonomics, and potential test/coverage gaps. A focused holistic review before `v0.2.0` will keep the project crisp, accurate, and maintainable.

## What Changes

- **Documentation & Spec Alignment:**
  - Audit `README.md`, `docs/THREAT_MODEL.md`, `SECURITY.md`, and `CONTRIBUTING.md` against actual CLI flags, MCP tool schemas, config keys, and behavior; remove stale or contradictory notes.
- **CLI & MCP Ergonomics Audit:**
  - Review help text, JSON/text output consistency, and error messages across CLI commands and MCP tools for clarity and actionability.
- **Test Reliability & Coverage Review:**
  - Audit flaky or timing-sensitive tests (especially on macOS CI), identify under-tested error paths across `internal/app`, `internal/mcp`, `internal/tmux`, `internal/recorder`, and `internal/sandbox`, and add targeted regression tests.

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-management`: Refine CLI/doctor output accuracy and error ergonomics where gaps are identified during the audit (if the exploration phase concludes no spec-level behavior changes are needed, this change may be scoped to docs/tests with `skip_specs: true`).
- `mcp-server`: Align MCP tool descriptions, error reporting, and edge-case test coverage with implemented behavior.

## Impact

- Documentation: `README.md`, `docs/THREAT_MODEL.md`, CLI help strings.
- Tests & minor ergonomics fixes across `cmd/taimux`, `internal/app`, `internal/mcp`, `internal/tmux`, `internal/recorder`, and `internal/sandbox`.
