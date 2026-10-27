# Tasks

## 1. Preserve recording data

- [x] 1.1 Replace destructive initialization with exclusive opaque run allocation and latest/legacy lookup; verify recorder regressions preserve root/sibling markers, repeated and concurrent runs, reject unsafe managed paths, and ignore incomplete runs.
- [x] 1.2 Bind CLI start, sampler, action writes, log, and replay to the correct run; verify CLI tests cover recorded restarts, post-exit lookup, slash names, and unrecorded name reuse without modifying historical data. Document the new layout and retention behavior in README.md.
- [x] 1.3 Export default replays outside the source recording using exclusive file creation, preserving explicit output paths; verify default legacy/new-run exports preserve source trees and existing output files, and document the destination behavior.

## 2. Integration validation

- [x] 2.1 Run the full Go suite, focused recorder/CLI race checks, go vet, strict OpenSpec validation, and git diff checks; record the results and any material limitations in design.md.
