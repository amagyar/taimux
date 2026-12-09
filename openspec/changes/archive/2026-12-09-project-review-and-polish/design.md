# Design

## Context

See [proposal.md](file:///Users/adev/projects/repos/taimux/openspec/changes/project-review-and-polish/proposal.md) for motivation and scope. `taimux` is currently at `v0.2.0` with 10 specifications, a Cobra CLI (`cmd/taimux`), an application service layer (`internal/app`), a stdio MCP server (`internal/mcp`), a tmux/containment runtime (`internal/tmux`, `internal/sandbox`), a flight recorder (`internal/recorder`), a terminal renderer (`internal/render`), and a live monitoring TUI (`internal/monitor`).

Because all changes in this pass are pre-`1.0` polish, bugfixes, documentation alignment, and test/CI hardening across existing packages, the design focuses on keeping shared validation, error serialization, and test isolation consistent across CLI and MCP without introducing new external dependencies or altering wire formats unnecessarily.

## Goals / Non-Goals

**Goals:**
- Enforce uniform security/contract invariants across CLI and MCP (watcher gating on mouse input, sanitized job errors, accurate timeout/error propagation, consistent viewport bounds).
- Standardize CLI `--format` validation, JSON error output, and non-HTML-escaped JSON encoding across commands while fixing `taimux doctor` text/JSON parity.
- Bring `README.md`, `SECURITY.md`, `docs/THREAT_MODEL.md`, `CONTRIBUTING.md`, and `openspec/specs/mcp-server/spec.md` into exact alignment with the `v0.2.x` codebase.
- Eliminate test `$HOME` pollution, LIFO cleanup races, and wall-clock/sleep flakes; close major unit-test coverage gaps; expand CI `-race` and add workflow timeouts.

**Non-Goals:**
- Renaming the Go module path (`github.com/adev/taimux` -> `github.com/amagyar/taimux`).
- Changing backwards-compatible defaults/shapes (`taimux job *` defaulting `--format` to `json`, `taimux_send` `enter_delay` duration string).
- Adding new user-facing features (`kill --format`, optional `<name>` on `log`/`replay`, MCP tool annotations).

## Decisions

### 1. Shared Viewport Bounds Across `start` and `resize`
- **Decision:** Define shared constants in `internal/app` (`MinViewportCols = 1`, `MaxViewportCols = 1000`, `MinViewportRows = 1`, `MaxViewportRows = 500`) and enforce them in both `Service.Start` (when `Cols`/`Rows` are non-zero) and `Service.Resize`. Mirror these limits in MCP schema (`taimux_start`, `taimux_resize`) and `validateTool`.
- **Rationale:** Previously `Start` allowed up to `4096x4096` while `Resize` capped at `1000x500`, allowing sessions that could not be resized back to their initial size and permitting oversized raster allocations.
- **Alternative considered:** Raising `Resize` to `4096x4096` — rejected because `1000x500` already exceeds any practical terminal viewport and aligns better with screenshot raster caps (`MaxRasterPixels = 16,000,000`).

### 2. Watcher-Gate Enforcement on Mouse Operations
- **Decision:** Call `s.checkWatcherGate(info)` in `Service.Mouse` immediately after binding and checking `PaneDead`, matching `Service.Exec`, `Service.Send`, and `Service.Submit`.
- **Rationale:** SGR mouse clicks, drags, and scrolls trigger real interactive state changes in TUIs and shells; routing the check through `Service.Mouse` protects both CLI (`click`, `scroll`) and MCP (`taimux_mouse`) from a single enforcement point.
- **Alternative considered:** Enforcing only in MCP — rejected because `--require-watcher` is a session-level policy that already applies uniformly to CLI and MCP for `exec`, `send`, and `job_submit`.

### 3. Structured Error Propagation & Sanitization Across `app` and `mcp`
- **Decision:**
  - Map `tmux.ErrWaitTimeout` -> `*app.Error{Code: "wait_timeout", ...}` and `context.Canceled`/`context.DeadlineExceeded` -> typed `*app.Error` in `internal/app/service.go` and `internal/app/jobs.go` (with actionable messages on `observationError` noting that a durable job may still be running and can be inspected/cancelled via `job` commands).
  - In `internal/mcp/server.go`, update `buildCaptureToolResult` and `taimux_exec` so that whenever `callErr != nil`, a structured error JSON block is appended alongside any partial capture/exec metadata (wrapping unexpected non-`*app.Error` failures as `internal_error`), and return an error rather than silently dropping `render.EncodePNG` failures.
  - In `internal/app/jobs.go` (`loadJob`, `jobLocation`), classify only `errors.Is(err, os.ErrNotExist)` as `job_not_found` with message `fmt.Sprintf("job %q not found", id)` (no host paths or syscall strings); return a sanitized non-`job_not_found` error for permission/corruption failures.
  - Tighten `applicationError` (`service.go`) to distinguish `session_already_exists` / `invalid_argument` from `session_unavailable`, wrap `ExecContained` failures consistently, fix field names in `Service.Wait` (`for`) and `validateObservation` (`settle`), and fix `PolicyError` (`--tmux-binary` -> `--tmux-bin` in `internal/config/config.go`).
- **Rationale:** Agents and scripts rely on structured error codes and messages to recover from timeouts and missing jobs; leaking `/tmp/taimux-state-<uid>/...` paths violates least-disclosure and returning `isError: true` with no error text makes timeouts opaque.

### 4. CLI `--format` Validation, JSON Consistency, and `doctor` Parity
- **Decision:**
  - Introduce small shared helpers in `cmd/taimux`:
    - `validateFormat(format string) error` accepting only `"text"` and `"json"` (case-insensitive) and returning `*app.Error{Code: "invalid_argument"}` otherwise.
    - `encodeJSON(w io.Writer, v any, indent bool) error` with `enc.SetEscapeHTML(false)` so `<`, `>`, and `&` are never escaped to `\u003c`/`\u003e`/`\u0026`.
    - `outputCLIError(w io.Writer, format string, err error) error` so every `--format json` command (`start`, `ls`, `resize`, `trust`, `doctor`, `exec`, `send`, `click`, `scroll`, `wait`, `capture`, `log`, `replay`, `version`, `job *`) emits a structured JSON error payload on failure (converting non-`*app.Error` failures cleanly instead of leaving stdout empty).
  - Add `json:"..."` `snake_case` tags to `config.SandboxConfig` and initialize `DiscoverLocalNerdFonts()` to `[]string{}` (non-nil) so `doctor --format json` has uniform `snake_case` keys and non-null slices.
  - Update `doctor` text output to print `require_watcher=%v`, the active font resolution chain, and any `Reconcile` error cleanly (fixing trailing/missing separator whitespace on `SandboxReason`/`FullContainmentReason`).
  - In `taimux exec` text mode, append a truncation marker with `job_id` and `next_offset` when `res.HasMore` is true. In `taimux job <op> --format text`, include `exit_code`, `reason`, and `output_incomplete` when present, and remove unreachable dead code in `cmd/taimux/jobs.go:75-80`.
  - Reject passing both `--cmd` and positional `-- command...` to `taimux start`, and fix `formatMouseEvent` in `internal/app/recording.go` to default `ScrollLines <= 0` to `3` matching `internal/tmux/mouse.go`.
- **Alternative considered:** Keeping PascalCase keys in `doctor --format json` for `effective_sandbox` — rejected because `taimux` is pre-`1.0`, every sibling field is already `snake_case`, and Go tests unmarshal via struct tags rather than PascalCase raw keys.

### 5. MCP Parameter Pointer Semantics & Validation Separation
- **Decision:**
  - Use `*int` for `TimeoutMs` in `taimux_job_wait` (nil -> 30s default; `*TimeoutMs == 0` -> indefinite wait), `ToCol`/`ToRow` in `taimux_mouse` (required when `action == "drag"`), and `Cols`/`Rows` in `taimux_start` (nil -> config default; non-nil `<= 0` -> `invalid_argument`).
  - Tighten `validateTool` in `internal/mcp/jobs.go`: handle empty/omitted `arguments` as `{}` (so tools with required fields still fail with `invalid_argument`), reject literal `null` arguments, validate `limit` (`>= 1`) and `offset` (`>= 0`) on `taimux_job_output`, wrap `json.Unmarshal` type mismatches as `invalid_argument`, and add `"additionalProperties": false` to all 14 tool schemas in `internal/mcp/server.go`.
  - Split region syntax validation (`ParseRegion`) from screenshot raster/font validation (`ValidateScreenshot`) in both `cmd/taimux/main.go` and `internal/mcp/jobs.go` so text-only `capture --region` never queries session geometry before `sessionEndedFallback` or enforces 16 MP raster limits.
- **Rationale:** Using pointer fields cleanly separates "omitted" from "explicit zero" without inventing sentinel values, and decoupling text region parsing from screenshot validation eliminates the `session_ended` regression.

### 6. Test Isolation, Deflaking, Coverage, and CI Hardening
- **Decision:**
  - Isolate `XDG_STATE_HOME` (`t.Setenv("XDG_STATE_HOME", t.TempDir())`) in all recording tests so tests never touch `~/.local/state/taimux/recordings-index.json`, and always allocate `t.TempDir()` *before* registering `t.Cleanup(KillAll)` so LIFO cleanup stops sessions/samplers first.
  - Convert `TestRasterizeSpeedUnder50ms` to `BenchmarkRasterize120x36WithRuler`; widen or synchronize transient-screen windows and blind sleeps in `send_test.go`, `server_test.go`, `main_test.go`, `jobs_test.go`, `watch_test.go`, `contained_attach_test.go`, `sampler_test.go`, and `tui_test.go`; cache `buildWatchHelper` once per package via `sync.Once`; remove obsolete `internal/tmux/exec_test.go` (and `exec_helper_test.go` if unused by other tests).
  - Add focused offline unit tests for `internal/recorder/user_index.go`, `internal/recorder/lock.go`, `internal/app/validation.go`, `internal/app/events.go`, `internal/app/termination.go`, `internal/mcp` (`taimux_job_status`/`taimux_job_cancel`, JSON-RPC errors `-32700`/`-32600`/`-32601`/`-32602`, `validateTool` branches), `cmd/taimux/jobs_test.go` (`job status`/`job cancel`), `internal/tmux/reconcile.go`, `internal/tmux/contained_exec.go` + `container_transport.go`, and `internal/sandbox/container.go`.
  - In `.github/workflows/security.yml`, expand `-race` to `go test -race ./...`, align Go version to `go-version-file: go.mod`, and set `timeout-minutes` on all jobs. In `.github/workflows/release.yml`, add `timeout-minutes`, run `go vet ./...`, and install `bubblewrap` on the Linux test job.

## Risks / Trade-offs

- **[Risk] `doctor --format json` `effective_sandbox` key rename breaks scripts parsing PascalCase keys** → Mitigation: Document clearly as a pre-`1.0` breaking fix in the release notes and `proposal.md`; all sibling keys were already `snake_case` and `taimux` is at `v0.2.0`.
- **[Risk] Stricter MCP/CLI validation (`--format`, `taimux_start` `cols<=0`, `taimux_mouse` drag without `to_col`/`to_row`, `start` `--cmd` + positional args) rejects previously tolerated malformed invocations** → Mitigation: All rejected inputs were silent bugs (dragging to `(0,0)`, ignoring positional args, ignoring format typos); return clear `invalid_argument` messages naming the offending flag/field.
- **[Risk] Expanding `go test -race ./...` in CI exposes latent races in `internal/monitor`, `internal/sandbox`, `internal/config`, or `internal/render`** → Mitigation: Run `go test -race ./...` locally during implementation and fix any surfaced races before merging.
- **[Risk] Removing `internal/tmux/exec_test.go` / `exec_helper_test.go` could break other `internal/tmux` tests if any still call `(c *Client).Exec`** → Mitigation: Grep all references to `Exec(` and `extractMarkedOutput` in `internal/tmux/*_test.go` before deleting `exec_helper_test.go`; keep minimal test helper if still used by watch/lifecycle tests, and delete only the obsolete unit tests for removed production code.
