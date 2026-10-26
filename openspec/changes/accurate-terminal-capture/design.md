# Design

## Context

`ParseANSI` stores one rune per cell and increments the column for every rune; font rasterization assumes a one-cell glyph mask. `captureSnapshot` mixes optional history into the ANSI text later rasterized using only viewport rows, while cursor metadata remains viewport-relative. `Rasterize` scales after allocating without a resource bound, and captures have no stable pagination identity. See `proposal.md` for motivation and the delta specs for behavior.

## Goals / Non-Goals

**Goals:** align visual and structured coordinates with tmux, prevent history/page options from changing mouse targets, and bound text/image responses predictably across CLI and MCP.

**Non-Goals:** a full terminal emulator, implementing a new font shaping engine, live subscriptions/delta-screen streaming, or command-output persistence. A glyph fallback may differ visually from a host terminal, but its occupied cells and following coordinates must remain correct.

## Decisions

### 1. Model terminal graphemes and continuation cells

Replace the single-rune cell assumption with a leading cell containing the grapheme text and terminal width plus explicit continuation cells. Keep style per occupied cell; combining characters attach to the preceding grapheme without column advance. Use one Unicode segmentation/width implementation shared by parsing, style-span extraction, and rasterization. Pin its version and configure ambiguous-width behavior consistently with the supported tmux/locale fixtures; no subsystem gets a separate rune-count shortcut.

ANSI parsing must keep style transitions outside the grapheme text and preserve the correct cell positions across rows. Render leading wide glyphs into masks covering their occupied width, composite combining marks on that base position, and skip independent foreground rendering for continuation cells. Extend glyph cache keys with grapheme/occupied width; retain procedural one-cell TUI primitives and existing font fallback. Cropping operates on cell rectangles and clips portions of a leading glyph instead of shifting remaining content. Style-span endpoints count cells rather than runes.

Alternative considered: increment by a rune-width helper only. That fixes basic CJK placement but leaves combining marks, joined emoji, multi-cell glyph drawing, and cropped continuation cells inconsistent.

### 2. Separate image viewport from selected textual history

Capture metadata and ANSI for the visible pane as a distinct view, with optional history selection carrying its actual number of retained rows. Use only viewport ANSI for images; keep `cursor_x`, `cursor_y`, crop, and ruler origin pane-relative. Text/style metadata reports `viewport_start_row` in the complete selected snapshot and each page's start position. Do not assume the requested scrollback count equals the actual count available.

Minimize capture races by issuing metadata/text reads against a pinned pane ID and reject/retry a geometry change during capture. Derive plain text and styles from the same selected ANSI snapshot where practical, rather than independently observing different screen states. The service may briefly coordinate snapshot reads but never hold a mutation lock across a wait/settle interval.

Alternative considered: offset cursor coordinates by the requested scrollback count. That makes screenshots historical and breaks the documented pane-relative click interface.

### 3. Page immutable, bounded capture snapshots

Build a snapshot from the requested viewport/history selection, capped at 16 MiB of text by retaining newest complete rows; record omitted row/byte counts explicitly. Default text pages to 64 KiB, max 1 MiB, without splitting a grapheme. Include `snapshot_id`, `has_more`, `next_cursor`, `text_start_row`, `text_start_col`, and `viewport_start_row`. Filter style spans to the returned page while preserving snapshot-relative row/cell coordinates. Screenshot metadata remains independent of the text page.

Store paged snapshots in a private namespace cache shared across CLI invocations and MCP, keyed by immutable session ID and random opaque snapshot ID. Tokens carry authenticated snapshot/offset information; reject malformed tokens, session mismatch, and unsupported selector combinations. Use a five-minute sliding expiry and a 128 MiB namespace cache budget with least-recently-used eviction; an expired/evicted cursor gives an explicit error rather than silently recapturing. Atomic snapshot creation plus a bounded index prevents partial reads and unlimited cache growth.

The first page selects oldest-to-newest text within the retained snapshot; continuation reads that same text despite subsequent terminal output. Full ordinary viewport responses remain unchanged when within budget. In text mode print a clearly separated continuation/truncation annotation after the terminal text; JSON/MCP return structured fields. Retention limits are about the full selected snapshot, while `max_bytes` controls a response page; neither is confused with the runtime's independent job-output offsets.

Alternative considered: use current scrollback line offsets as cursors. New output changes those offsets and can duplicate or skip content between requests.

### 4. Validate bounds before actions and allocations

Centralize validation used by CLI, MCP, recording render calls, and the renderer itself. Require finite scale in [0.25, 4], font size in [6, 48], scrollback in [0, 50000], and page budgets in [1, 1048576]. Check positive pane dimensions, crop containment, and overflow-safe grid/image arithmetic; reject images above 16 million pixels including rulers and final scaling. Validate both the unscaled source allocation and final destination, since a small scale does not make a huge source safe. Clamp nothing silently.

For send/mouse with a requested image, validate before injecting any action through the service. Limit JSON schema values consistently with the actual validators, including the shared capture options on send/mouse/wait, not just `capture`. A grapheme larger than a requested page produces `budget_too_small` with the required size. Report unsupported widths or geometry explicitly rather than panic or allocate unbounded buffers.

Alternative considered: a response-only truncation pass. It would still allocate large images, corrupt Unicode/page coordinates, or send actions before discovering invalid render options.

## Risks / Trade-offs

- [Terminal Unicode tables vary] → Pin the width implementation, test against supported tmux versions on macOS and Linux, and document the chosen ambiguous-width/locale policy. Do not promise identical emoji art from every host font.
- [Wider glyph masks affect clipping/cache memory] → Cover boundaries with targeted grid and image assertions, retain one-cell primitive tests, and cap cache/snapshot resources.
- [Default budgets change huge responses] → Make truncation explicit with retrievable continuation data; preserve small captures and existing coordinate fields.
- [Shared capture DTO overlaps runtime service work] → Keep this change's deltas limited to structured capture and screenshots; runtime changes different requirements in `agent-interaction`, so archive/apply in either order without replacing each other's blocks.

## Migration Plan

1. Add grapheme/continuation cells and update parser, glyph masks, style spans, crop, ruler, and cursor consumers together.
2. Separate visible ANSI and textual history in capture results, retaining existing field meanings.
3. Add validated bounded snapshots, private cache, CLI flags, and MCP fields across capture-producing tools.
4. Verify cross-interface pagination while the pane changes, real tmux Unicode coordinates, and bounded allocation rejection. Rollback invalidates new cursor tokens explicitly but leaves user screenshots and recordings untouched.

## Review Coverage

Owns finding 9 (Unicode coordinates) and the bounded/incremental capture enhancement. Also prevents textual scrollback from shifting screenshot coordinates and adds allocation bounds needed for safe image requests. Command output remains owned by `durable-agent-runtime`.
