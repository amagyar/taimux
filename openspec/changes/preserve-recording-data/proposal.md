# Proposal

## Why

Recording initialization recursively deletes a path derived from the session name. A name such as `/` can erase the configured recording root, and an ordinary restart erases the previous recording.

## What Changes

- Allocate each recording in a fresh, exclusive directory under `<output_dir>/runs/<opaque_id>`; treat session names only as metadata.
- Preserve existing files and recordings on initialization, including failed initialization.
- Bind active recording writers to the allocated directory. Resolve historical log/replay requests to the latest completed initialization for that name, with safe legacy lookup.
- **BREAKING**: write default replay exports to unique temporary files outside the source recording, replacing the former `<recording>/replay.html` default; retain explicit `--html` destination selection.
- **BREAKING**: newly created recordings use opaque run directories rather than `<output_dir>/<name>`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `session-recording`: Non-destructive recording initialization and compatible latest-recording lookup.

## Impact

Touches `internal/recorder`, CLI recording integration, tests, and recording documentation. No new dependencies. This extracts the urgent data-loss fix from `reliable-session-recording`; namespace-aware indexing, writer serialization, comprehensive filesystem confinement, explicit run selection, and replay content safety remain in that broader change.
