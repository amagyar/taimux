# Proposal

## Why

The review reproduced incorrect screenshot columns after wide Unicode characters and combining marks, undermining ruler-based mouse interaction. Bounded and incremental captures are also needed to avoid sending entire terminal histories to agents on each inspection.

## What Changes

- Model grapheme clusters, zero-width combining marks, and wide-cell continuation positions consistently in screenshots, cropping, style spans, and cursor overlays.
- Keep screenshot coordinates relative to the visible pane even when textual scrollback is requested.
- Add bounded text captures with explicit truncation metadata and opaque continuation tokens that read a stable snapshot without splitting UTF-8 or terminal graphemes.
- Validate geometry, crop, scale, scrollback, and output limits before image allocation or terminal mutation; publish matching CLI/MCP limits.
- Preserve existing defaults for ordinary viewport captures and existing key coordinates.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `terminal-screenshot`: Render Unicode according to terminal cells and bound raster allocations.
- `agent-interaction`: Return bounded, resumable capture text with clear viewport/scrollback coordinate metadata.

## Impact

Touches `internal/render/ansi.go`, font/glyph rasterization, `internal/tmux/send.go`, shared capture option validation, CLI and MCP capture schemas, documentation, and rendering/integration tests. Can start independently; merge adapters against `durable-agent-runtime`'s shared service when available. This change does not implement durable command-output storage, which belongs to `command-jobs`.
