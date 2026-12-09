# Proposal

## Why

After shipping 10 core capabilities and tagging `v0.2.0` (including `taimux top` and verified Linux/macOS full containment), a holistic codebase audit surfaced documentation drift, CLI/MCP ergonomics gaps, timing-sensitive and state-leaking tests, and a small set of contract/security bugs (such as mouse input bypassing `--require-watcher`, `taimux_job_wait` ignoring `timeout_ms: 0`, and `job_not_found` leaking host paths). Resolving these in one focused post-`v0.2.0` polish pass keeps `taimux` crisp, accurate, and maintainable before `v1.0`.

## What Changes

- **Security & Contract Fixes:**
  - Enforce the `--require-watcher` / `mcp.require_watcher` gate on mouse operations (`click`, `scroll`, `taimux_mouse`) in addition to `exec`, `send`, and `job_submit`.
  - Fix `taimux_job_wait` so explicit `timeout_ms: 0` waits indefinitely instead of falling back to 30 seconds.
  - Surface explicit error details in MCP `taimux_send`/`taimux_mouse`/`taimux_wait`/`taimux_capture` wait timeouts, `taimux_exec` partial-result failures, and PNG encoding failures.
  - Sanitize `job_not_found` errors so host state paths and raw syscall strings are never leaked, and avoid misclassifying non-ENOENT failures as `job_not_found`.
  - **BREAKING**: Serialize `effective_sandbox` in `taimux doctor --format json` using `snake_case` JSON field names (matching sibling keys) and emit `[]` instead of `null` for empty `discovered_fonts`.
  - Fix the `PolicyError` hint for project `tmux.binary` from `--tmux-binary` to `--tmux-bin`.
- **CLI & MCP Ergonomics:**
  - Validate `--format` across commands (reject unknown values instead of silent fallback), consistently emit structured JSON errors in `--format json` mode, and disable HTML escaping on CLI JSON encoders.
  - Emit a truncation notice and `job_id` hint when `taimux exec` text output exceeds 64 KiB, include `exit_code`/`reason` in `taimux job <op> --format text`, and remove dead code in `cmd/taimux/jobs.go`.
  - Align `taimux doctor` text output with JSON/spec expectations (`require_watcher`, active font resolution chain, non-discarded `Reconcile` errors).
  - Fix validation edge cases: separate text-only `capture --region` from screenshot validation (preserving `session_ended` fallback), require explicit `to_col`/`to_row` on `taimux_mouse` drags, reject non-positive `cols`/`rows` in `taimux_start`, align `start` and `resize` viewport dimension caps, reject passing both `--cmd` and positional args to `taimux start`, tighten MCP `validateTool` (omitted/`null` args, `limit`/`offset`, `additionalProperties: false` across all 14 tools), fix default scroll lines in flight-recorder summaries, and clean up CLI/MCP help descriptions.
- **Documentation & Spec Alignment:**
  - Update `README.md`, `SECURITY.md`, `docs/THREAT_MODEL.md`, and `CONTRIBUTING.md` to remove stale/contradictory claims (daemon cleanup availability, screenshot/render limits, `.taimux.yaml` `tmux.binary`, permissive cosign identity regex, native Docker table clash, `0.1.x` version support) and document missing commands, flags, `mcp.*` config keys, and environment variables.
  - Correct minor drift in `openspec/specs/mcp-server/spec.md` (`command` vs `cmd`, 9 non-job tools, `mcp.require_watcher` cross-reference).
- **Test Reliability, Coverage & CI Hygiene:**
  - Isolate `XDG_STATE_HOME` in recording tests and fix LIFO `t.TempDir()` vs `KillAll` cleanup ordering.
  - Deflake timing-sensitive tests (`TestRasterizeSpeedUnder50ms` -> benchmark, `WaitForGone` races, blind sleeps in `jobs_test.go`, `watch_test.go`, `contained_attach_test.go`, and `sampler_test.go`), cache `buildWatchHelper` per package, and remove obsolete `internal/tmux/exec_test.go`.
  - Add targeted unit tests for zero-coverage modules and untested error paths (`user_index.go`, `lock.go`, `validation.go`, `events.go`, `termination.go`, CLI/MCP `job status`/`job cancel`, MCP JSON-RPC/validation errors, `reconcile.go`, offline `contained_exec.go`/`container_transport.go`, and `sandbox/container.go`).
  - Expand `go test -race` in `.github/workflows/security.yml` to `./...`, add job `timeout-minutes`, align Go version pinning to `go.mod`, and run `go vet` + install `bubblewrap` in `.github/workflows/release.yml`.

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-management`: Enforce watcher gating on mouse operations (`click`, `scroll`, `taimux_mouse`), align `taimux doctor` text/JSON diagnostics (snake_case `effective_sandbox`, `[]` empty `discovered_fonts`, `require_watcher`, active font chain), and clarify shared viewport bounds and `--format` validation behavior.
- `mcp-server`: Guarantee explicit error reporting on wait/exec/PNG failures and sanitized `job_not_found` errors, fix `taimux_job_wait` `timeout_ms: 0` indefinite wait, tighten tool schema/argument validation, and correct minor spec drift (`command` argument name, tool count, `mcp.require_watcher`).

## Impact

- CLI & App: `cmd/taimux/main.go`, `cmd/taimux/jobs.go`, `internal/app/service.go`, `internal/app/jobs.go`, `internal/app/validation.go`, `internal/app/recording.go`, `internal/config/config.go`, `internal/render/font.go`.
- MCP Server: `internal/mcp/server.go`, `internal/mcp/jobs.go`.
- Docs & CI: `README.md`, `SECURITY.md`, `docs/THREAT_MODEL.md`, `CONTRIBUTING.md`, `.github/workflows/security.yml`, `.github/workflows/release.yml`.
- Tests across `cmd/taimux`, `internal/app`, `internal/mcp`, `internal/tmux`, `internal/recorder`, `internal/sandbox`, `internal/render`, `internal/monitor`.
- Explicitly deferred (out of scope): `go.mod` module path rename (`github.com/adev/taimux` -> `github.com/amagyar/taimux`), changing `taimux_send` `enter_delay` format, changing `taimux job *` default `--format`, and new optional CLI/MCP features (`kill --format`, optional `<name>` on `log`/`replay`, MCP tool annotations).
