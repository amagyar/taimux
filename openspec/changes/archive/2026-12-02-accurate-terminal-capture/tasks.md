# Tasks

## 1. Make the cell model Unicode-aware

- [x] 1.1 Introduce leading grapheme cells, occupied width, and continuation cells using one pinned segmentation/width policy; verify grid positions for `A界B`, decomposed accents, variation selectors, joined emoji, and styled boundaries.
- [x] 1.2 Update font rasterization/cache keys to handle wide masks and combining overlays while skipping independent continuation glyphs; verify following glyph positions and existing procedural border/Nerd Font fallbacks remain correct.
- [x] 1.3 Update style-span extraction, crop clipping, rulers, and cursor overlays to use terminal cells rather than rune counts; verify a crop through a wide glyph and a cursor after combining text preserve actual pane coordinates.
- [x] 1.4 Add native tmux fixtures comparing cursor columns and rendered cells under the documented Unicode/locale policy; verify supported macOS/Linux tmux configurations and document ambiguous-width behavior and font-art limitations.

## 2. Keep viewport imagery separate from history

- [x] 2.1 Split viewport ANSI from selected textual scrollback and report the actual `viewport_start_row`; verify screenshots of a distinctive current row are identical with and without requested history.
- [x] 2.2 Pin capture operations to pane identity and detect/retry geometry changes, deriving plain text/styles from a consistent ANSI selection where possible; verify cursor, text, and style metadata do not silently describe different pane geometries.
- [x] 2.3 Document viewport-relative image/click coordinates versus snapshot-relative text/style rows; verify documented crop/ruler examples still point to the correct cells when history is included.

## 3. Add bounded immutable capture snapshots

- [x] 3.1 Build snapshots with a 16 MiB retained-text bound and explicit omitted row/byte counts; verify oversized selections retain newest complete rows and ordinary viewport captures remain complete.
- [x] 3.2 Implement 64 KiB default/1 MiB maximum text pages without splitting UTF-8 or graphemes; verify concatenated pages reconstruct the retained snapshot and a too-small grapheme budget returns an actionable error.
- [x] 3.3 Add a private cross-process snapshot cache with session-bound opaque tokens, five-minute sliding expiry, atomic publication, and a 128 MiB namespace budget; verify invalid/session-mismatched/expired/evicted cursors fail explicitly.
- [x] 3.4 Page matching style spans and expose snapshot/page positions, `has_more`, and `next_cursor`; verify pages remain stable while the live pane scrolls and contain no duplicated/skipped text or misplaced spans.
- [x] 3.5 Add CLI `--max-bytes`/`--cursor` and MCP `max_bytes`/`cursor` across capture-producing adapters, rejecting new selectors on continuation reads; verify CLI-first/MCP-next and MCP-first/CLI-next pagination against the same session.
- [x] 3.6 Update help/tool schemas/README with budgets, continuation errors, and text-mode markers; verify small captures preserve existing fields and text examples expose truncation without confusing it with terminal content.

## 4. Validate before actions and allocations

- [x] 4.1 Add shared finite-value, crop-containment, scrollback, and overflow-safe grid/image validation with 16 million pixel checks on source and scaled images; verify invalid scale/font/region and excessive dimensions return errors without allocation panics.
- [x] 4.2 Apply validation before send/mouse injection and in standalone recorder/render paths, not only capture adapters; verify invalid screenshot options cause no terminal input and a failed MCP image request leaves the server responsive.
- [x] 4.3 Publish identical CLI/MCP constraints for scale [0.25,4], font size [6,48], scrollback [0,50000], and page budgets; verify boundary cases, non-finite configuration values, and ordinary default rendering match documentation.

## 5. Validate complete agent capture workflows

- [x] 5.1 Run `go test ./...`, relevant snapshot concurrency cases with `go test -race`, and `go vet ./...`; verify live Unicode capture/ruler/mouse alignment, history-independent screenshots, stable pagination, and rejection of oversized image requests on macOS and Linux.
