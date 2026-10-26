# Tasks

## 1. Eliminate destructive name-based storage

- [ ] 1.1 Remove destructive initialization based on session display names and introduce exclusive opaque run IDs; verify starting recorded `/` and restarting the same name preserve the recording root and all sibling/prior runs.
- [ ] 1.2 Add directory-rooted containment and validated managed relative paths for metadata, index, frames, and replay reads; verify traversal, symlink destinations, and concurrent symlink replacement cannot modify or read outside the selected root.
- [ ] 1.3 Add versioned run metadata and an atomic namespace/name-to-latest-run index; verify equal names in different namespaces and reused session names resolve to distinct immutable runs.
- [ ] 1.4 Add `--run` selection and validated read-only legacy readers to log/replay; verify old fixtures remain readable and malformed/unsafe legacy names fail without writes.
- [ ] 1.5 Document new directory layout, returned run metadata, preserved histories, permissions, and explicit run selection; verify README examples resolve the intended latest/earlier run.

## 2. Serialize durable recording commits

- [ ] 2.1 Introduce a run-scoped interprocess lock around sequence/digest/frame/event/checkpoint updates; verify 32 independent producers plus a sampler yield unique increasing sequences and nondecreasing elapsed offsets.
- [ ] 2.2 Publish immutable frames through unique temporary files and atomic publication before acknowledged event append; verify concurrent snapshots never replace another event's PNG or reference an unpublished frame.
- [ ] 2.3 Add durable append/checkpoint ordering and validated committed-prefix reads; inject failure after frame publication, partial event append, event sync, and checkpoint replacement and verify valid history survives recovery.
- [ ] 2.4 Recover incomplete tails without silently skipping corrupt interior events or reusing committed frame references; verify a truncated last line is quarantined while an interior corruption produces an explicit diagnostic.
- [ ] 2.5 Replace full-log rereads on each sampler tick with validated checkpoint/tail state; verify idle ticks write no duplicate frames and a representative long recording does not reread its entire log per sample.
- [ ] 2.6 Document local-filesystem/locking requirements and writer failure behavior; verify unsupported locking or storage failures are reported instead of ignored.

## 3. Make HTML export inert

- [ ] 3.1 Replace unescaped trusted-JavaScript payload insertion with HTML-safe serialized data; verify recorded `</script>`, quotes, ampersands, and Unicode survive round-trip as data without breaking the player.
- [ ] 3.2 Replace user-controlled timeline `innerHTML` with DOM nodes and `textContent`; verify HTML-looking session names, event types, and summaries display literally and create no injected elements.
- [ ] 3.3 Add a browser replay fixture with script/event-handler sentinels and validated frame references; verify none execute, no external assets are fetched, and playback/scrubbing/speed/idle controls still work offline.
- [ ] 3.4 Document safe standalone sharing and run selection using the corrected exporter; verify both legacy and new-layout recordings produce usable self-contained HTML.

## 4. Integrate transport-independent recording

- [ ] 4.1 Connect the shared service hooks from `durable-agent-runtime` to recording startup and active immutable run identity; verify configuration-enabled CLI and MCP starts allocate equivalent recordings.
- [ ] 4.2 Make initialization transactional for the newly created session/run and pass resolved sampler settings directly; verify directory/sampler failures return errors and clean only newly allocated partial resources.
- [ ] 4.3 Record each accepted start/exec/send/mouse/wait/capture/kill action once with correlated job completion events; verify repeated observers do not duplicate execution and CLI/MCP workflows produce equivalent event semantics.
- [ ] 4.4 Remove CLI-only hooks and name-based recording fallback, and surface subsequent recording-health errors; verify an unrecorded reused name does not modify its old run and a failed writer does not erase the action's real execution outcome.
- [ ] 4.5 Reconcile sampler exit/restart by session ID and run ID; verify an old sampler cannot append to a new incarnation after rapid kill/start name reuse.
- [ ] 4.6 Update configuration and CLI/MCP recording documentation; verify `recording.enabled`, interval, output root, returned run ID, and startup failures match the published examples.

## 5. Validate complete recording workflows

- [ ] 5.1 Run `go test ./...`, recorder concurrency cases with `go test -race`, and `go vet ./...`; verify live sampler/CLI/MCP concurrency, crash recovery, safe run lookup, old fixture reads, and inert browser replay on macOS and Linux.
