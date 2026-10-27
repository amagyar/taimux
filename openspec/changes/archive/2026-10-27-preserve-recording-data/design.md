# Design

## Context

See proposal.md for the data-loss trigger. CLI start currently passes a name-derived path to initialization and stores that same path in `@taimux_record_dir`. The sampler already accepts an explicit directory. Historical log/replay currently falls back to the name-derived path.

## Goals / Non-Goals

**Goals:** Remove recursive deletion from recording initialization, preserve repeated runs, and retain active and post-exit log/replay behavior.

**Non-Goals:** Namespace-aware historical selection, explicit run-selection flags, multi-process event serialization, sampler session-identity binding, and complete confinement of all recorder reads/writes. These remain part of `reliable-session-recording`.

## Decisions

1. Allocate `<root>/runs/<32-hex-random-id>` exclusively using directory-rooted filesystem operations. New directories are owner-only. Initialize frames and events first, publish metadata last using exclusive creation, and never remove pre-existing or partially initialized directories. Session names remain metadata, including `/`. Reject empty names before filesystem changes. Simply rejecting `/` would leave ordinary name-reuse data loss unresolved.
2. Resolve the configured output root independently of the session name. Canonicalize the explicit root and reject a symlink or non-directory at the managed `runs` component. Hold directory handles during initialization so replacement cannot redirect initialization outside the configured root. Comprehensive protection of ongoing writes is deferred as already planned.
3. Store the allocated `Recorder.Dir` in tmux and pass it to the background sampler. Action hooks require that explicit session option; they never search historical data. Historical reads scan valid opaque run directories for matching metadata and choose the latest `started_at`, with run ID as a deterministic tie-break. This avoids adding a mutable index to an urgent fix.
4. Fall back to existing `<root>/<name>` recordings only for safe single-component names, with matching metadata. Do not traverse unsafe names, symlinked legacy directories, or symlinked run entries. Old recordings are never migrated or reused for new writes.
5. Default replay exports use a uniquely named `taimux-replay-*.html` file in the OS temporary directory, created exclusively with owner-only permissions. This keeps exports outside the source tree even when the current directory is inside the recording. Reject a temporary directory inside the recording with an error directing callers to select an external `--html` path. An explicit `--html` path retains deliberate destination selection and overwrite behavior. Regression tests compare the entire source tree before and after export, including an existing legacy `replay.html`.

## Risks / Trade-offs

- [Linear historical lookup] → Accept scanning run metadata for this small fix; namespace-aware indexed lookup remains in the broader recording change.
- [Interrupted initialization leaves an unused run] → Publish metadata last and ignore incomplete runs; retaining partial data avoids destructive cleanup logic.
- [Disk retention grows] → Document preservation; no automatic deletion policy is introduced.
- [New layout overlaps the broader proposal] → Keep the planned `runs/<id>` layout; the broader change must build on this allocator rather than reset recording directories.

## Migration Plan

Deploy without moving existing directories. New runs use the new layout; safe legacy history remains readable. Do not roll back to the destructive initializer against a recording root containing valuable data.

## Validation

- The disposable-root preservation regression failed against the original initializer because `/` initialization removed its marker. It passes with the new allocator.
- Recorder regressions verify distinct concurrent runs, unchanged prior history, owner-only initial storage, unsafe managed paths, incomplete-run filtering, and legacy lookup.
- CLI integration verifies ordinary and slash-name recorded restarts, active and post-exit log/replay, unchanged root/sibling markers, and unrecorded reuse of both new and legacy histories.
- Default replay regressions verify legacy and new-run source trees remain unchanged, exports have distinct owner-only paths, prior exports remain intact, and a temporary directory inside the recording is rejected without writes. CLI JSON output reports a usable default export path.
- `go test ./...`, `go test -race ./internal/recorder ./cmd/taimux`, `go vet ./...`, strict OpenSpec validation, and `git diff --check` pass on macOS.
- The renderer warning was resolved separately with a test-only correction: `TestFourStageFontPipelineAndGlyphCache` now verifies italic pixel differences against the embedded Go Mono font, rather than an auto-discovered local font whose glyph can legitimately produce the same pixels under this transform. The pixel assertion remains intact, and repeated italic lookups must also return the cached mask. This test passes with and without the race detector; production renderer code is unchanged.
