# Tasks

## 1. Core App & Config Security and Contract Fixes

- [ ] 1.1 Enforce `checkWatcherGate(info)` in `Service.Mouse` (`internal/app/service.go`) and add regression tests confirming unwatched `click`, `scroll`, and `taimux_mouse` fail with `no_watcher` and succeed once a read-only watcher attaches.
- [ ] 1.2 Define shared viewport dimension bounds (`1..1000` cols, `1..500` rows) in `internal/app/service.go`, enforce them uniformly in `Service.Start` and `Service.Resize`, and verify via unit tests that both reject out-of-bounds dimensions with `invalid_argument`.
- [ ] 1.3 Sanitize `job_not_found` error construction in `internal/app/jobs.go` (`loadJob`, `jobLocation`) so only `os.ErrNotExist` maps to `job_not_found` without host filesystem paths or raw syscall strings, and add unit tests covering missing jobs and non-ENOENT failures.
- [ ] 1.4 Map `tmux.ErrWaitTimeout`, `observationError`, `Service.Exec` cancelled/contained failures, `applicationError` duplicate/invalid session names, and `Service.Wait`/`validateObservation` field errors to accurate actionable `*app.Error` values, fix `formatMouseEvent` default scroll lines (`3`) in `internal/app/recording.go`, and verify with `internal/app` unit tests.
- [ ] 1.5 Fix `PolicyError` flag hint (`--tmux-binary` -> `--tmux-bin`) and stale `MCPConfig` comment in `internal/config/config.go`, add `snake_case` `json:` tags on `config.SandboxConfig`, initialize `DiscoverLocalNerdFonts()` to `[]string{}` in `internal/render/font.go`, and verify with `go test ./internal/config ./internal/render`.

## 2. MCP Server Error Reporting & Validation Hardening

- [ ] 2.1 Change `TimeoutMs` to `*int` in `taimux_job_wait` (`internal/mcp/server.go`) so explicit `timeout_ms: 0` waits indefinitely while omitted defaults to 30s, and add an MCP test verifying `timeout_ms: 0` does not fall back to 30s.
- [ ] 2.2 Preserve structured error blocks alongside partial results in `buildCaptureToolResult`, `taimux_exec`, and `render.EncodePNG` error paths (`internal/mcp/server.go`), and verify with MCP tests covering wait timeout, observation cancellation, and exec failure responses.
- [ ] 2.3 Tighten MCP schemas, descriptions, and argument validation (`internal/mcp/server.go`, `internal/mcp/jobs.go`): add `additionalProperties: false` to all 14 tools, use `*int` for `taimux_mouse` `to_col`/`to_row` and `taimux_start` `cols`/`rows`, reject omitted/`null` arguments and out-of-range `limit`/`offset`, wrap JSON unmarshal mismatches as `invalid_argument`, decouple text-only `capture` `region` parsing from screenshot validation, polish tool/parameter descriptions, and verify with unit/integration tests covering `validateTool`, JSON-RPC errors (`-32700`/`-32600`/`-32601`/`-32602`), text-only `capture` `session_ended`, and `taimux_job_status`/`taimux_job_cancel`.

## 3. CLI Ergonomics, `--format` Consistency & `doctor` Parity

- [ ] 3.1 Add shared `--format` validation (`text`/`json`), non-HTML-escaped JSON encoding (`SetEscapeHTML(false)`), and consistent JSON error output across all format-supporting CLI commands (`cmd/taimux/main.go`, `cmd/taimux/jobs.go`), and verify with CLI tests asserting invalid `--format` rejection and structured JSON errors on `start`, `ls`, `trust`, `doctor`, `click`, `scroll`, `log`, `replay`, and `job *`.
- [ ] 3.2 Update `taimux doctor` text output (`cmd/taimux/main.go`) to display `require_watcher`, active font resolution chain, clean reason separators, and `Reconcile` errors; update `TestDoctorCommand` and `TestCLIDoctorAndStartEffectivePolicyOutput` to verify `snake_case` `effective_sandbox`, `discovered_fonts: []`, and text output parity.
- [ ] 3.3 Polish CLI text output, validation, and help strings (`cmd/taimux/main.go`, `cmd/taimux/jobs.go`): append truncation marker with `job_id` and `next_offset` on `taimux exec` text output >64 KiB, include `exit_code`/`reason`/`output_incomplete` in `taimux job <op> --format text`, remove dead code in `cmd/taimux/jobs.go:75-80`, reject passing both `--cmd` and positional args on `taimux start`, separate text-only `capture --region` from screenshot validation, update stale CLI help strings, and verify with `cmd/taimux` tests including CLI `job status` and `job cancel`.

## 4. Documentation & Governance Alignment

- [ ] 4.1 Update `README.md` to fix stale/contradictory claims (full daemon cleanup availability, screenshot/render limits, `.taimux.yaml` `tmux.binary`, cosign identity regex, native Docker table clash) and document missing commands (`trust`, `version`), flags (`--tmux-bin`, `--require-watcher`, `start` flags), `mcp.*` config keys, project trust workflow, full `--cursor` restrictions, MCP tool args (`max_bytes`, `cursor`), and env vars (`XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `TAIMUX_BINARY_PATH`, `TAIMUX_CONFORMANCE_*`), cross-checking every flag and key against `cmd/taimux` and `internal/config`.
- [ ] 4.2 Update `SECURITY.md` (`0.2.x` supported version, SLSA provenance note), `docs/THREAT_MODEL.md` (`mcp.require_watcher` in Sections 1–2, `$XDG_CONFIG_HOME`, `trust --revoke/--list`), and `CONTRIBUTING.md` (Linux containment conformance testing), verifying accuracy against `internal/version/version.go` and `.github/workflows/`.

## 5. Test Reliability, Coverage Gaps & CI Hardening

- [ ] 5.1 Isolate `XDG_STATE_HOME` (`t.Setenv("XDG_STATE_HOME", t.TempDir())`) across all recording tests (`internal/app/recording_test.go`, `internal/mcp/recording_test.go`, `cmd/taimux/main_test.go`, `cmd/taimux/recording_test.go`), fix LIFO `t.TempDir()` vs `KillAll` cleanup ordering, join background daemon goroutines on cleanup, and verify tests pass without creating or modifying `~/.local/state/taimux/recordings-index.json`.
- [ ] 5.2 Deflake timing-sensitive tests and reduce test overhead: convert `TestRasterizeSpeedUnder50ms` (`internal/render/raster_test.go`) to a benchmark, replace blind sleeps and tight transient windows with polling/synchronization in `send_test.go`, `server_test.go`, `main_test.go`, `jobs_test.go`, `watch_test.go`, `contained_attach_test.go`, `sampler_test.go`, and `tui_test.go`, cache `buildWatchHelper` via `sync.Once`, and remove obsolete `internal/tmux/exec_test.go` (and `exec_helper_test.go` only if unreferenced), verifying repeated test runs pass reliably.
- [ ] 5.3 Add offline unit tests covering zero/low-coverage modules: `internal/recorder/user_index.go`, `internal/recorder/lock.go`, `internal/app/validation.go`, `internal/app/events.go`, `internal/app/termination.go`, `internal/tmux/reconcile.go` remaining states, `internal/tmux/contained_exec.go` + `container_transport.go`, and `internal/sandbox/container.go`, verifying all pass with `go test -race`.
- [ ] 5.4 Update `.github/workflows/security.yml` (`go test -race ./...`, `timeout-minutes`, `go-version-file: go.mod`), `.github/workflows/release.yml` (`timeout-minutes`, `go vet ./...`, `bubblewrap` on Linux test job), and `.gitignore` (`.DS_Store`, `results.sarif`, `*.tgz`, `.env*`), verifying workflow YAML validity and `go test ./cmd/taimux -run TestRelease`.

## 6. End-to-End Verification

- [ ] 6.1 Run `go vet ./...` and `go test -race -count=1 ./...` across the full repository and verify zero failures, zero race detector warnings, and clean `git status`.
