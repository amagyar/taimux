# Design

## Context

See `proposal.md` for motivation. Currently:
- `Client.Capture` (`internal/tmux/send.go`) evaluates `--wait-for` against the full viewport immediately on the first poll, which returns prematurely when the target pattern is already present from an earlier turn.
- `--settle` (`internal/tmux/send.go`) begins counting stability immediately even when `strings.TrimSpace(snap.Text) == ""`, returning a blank capture when a TUI takes longer than the settle window to draw its initial screen.
- `captureSnapshot` only calls `capture-pane -p -t <pane>` (visible viewport only) and discards parsed cell style spans unless rendering a full PNG.
- `render.RenderPNG` (`internal/render/png.go`) always renders the entire `Cols x Rows` grid at 1x scale.

## Goals / Non-Goals

**Goals:**
- Provide `--wait-for-new <regex>` (and baseline snapshot comparison before `Send`/`Mouse`) so agents can reliably wait for new TUI output when a recurring prompt/status string is already on screen.
- Ensure `--settle` waits for the first non-blank frame before starting the stability timer (falling back to timeout if the screen remains blank).
- Provide `taimux wait <name>` (`--for`, `--wait-for`, `--wait-for-new`, `--settle`) and `taimux_wait` in MCP, logged as a `"wait"` event in `events.jsonl`.
- Support `--scrollback <lines>` and `--styles` on `capture` (`taimux_capture`).
- Support `--region <col>,<row>,<w>,<h>` and `--scale <factor>` on screenshots, and print the saved screenshot path + dimensions in text mode.

**Non-Goals:**
- OCR or external image processing dependencies (all cropping and scaling stay in pure Go `image` / `x/image/draw`).

## Decisions

1. **Change-aware `--wait-for-new <regex>` via baseline match count & text comparison**:
   - Before `Send` or `Mouse` dispatches input (or at the start of `Capture`/`Wait` when `WaitForNew` is set), capture an initial baseline text snapshot `baselineText` and count `len(pattern.FindAllStringIndex(baselineText, -1))`.
   - During polling, `WaitForNew` is satisfied when either `len(pattern.FindAllStringIndex(snap.Text, -1)) > baselineCount` OR (`snap.Text != baselineText` and the match appears at a new trailing offset/line).
   - *Alternative considered*: Clearing the screen before every `send`. Rejected because clearing a full-screen TUI (`opencode`, `vim`, `htop`) corrupts application state.

2. **Non-blank gate for `--settle`**:
   - In `Client.Capture`, while `strings.TrimSpace(snap.Text) == ""`, `stableSince` is reset to `time.Now()` on each poll so `--settle` does not complete on a blank screen while an app is still booting. If `deadline` expires while still blank, `Capture` returns the blank snapshot with `ErrWaitTimeout` as usual.

3. **Compact `--styles` representation from `render.ParseANSI`**:
   - Reuse `render.ParseANSI(ansiText, cols, rows)` to group contiguous cells on the same row that share non-default style attributes (`fg`, `bg`, `bold`, `dim`, `italic`, `underline`, `inverse`) into `StyleSpan{Row, StartCol, EndCol, Text, FG, BG, Bold, Dim, Italic, Underline, Inverse}`.
   - In `--format json`, include `styles: []StyleSpan` on `CaptureResult`. In `--format text`, append a compact `[styles]` section listing styled spans.

4. **Pure-Go `--region` cell cropping and `--scale` nearest/bilinear scaling**:
   - In `render.RasterOptions`, add `Region *CropRegion` (`Col, Row, Width, Height` in cells) and `Scale float64`.
   - When `Region` is set, slice the parsed `[][]Cell` grid to `[Row : Row+Height][Col : Col+Width]` before rasterizing (and offset ruler labels to start at `Region.Col` / `Region.Row`).
   - When `Scale > 0 && Scale != 1.0`, scale the rendered `*image.RGBA` using `golang.org/x/image/draw.CatmullRom` (or `NearestNeighbor` for crisp integer scales).

## Risks / Trade-offs

- **[Risk] Legitimate blank screen with `--settle`** → If a command intentionally clears the screen and produces no prompt at all, `--settle` will wait until `--timeout` and return the snapshot. Agents expecting an empty screen can omit `--settle` or use a short `--timeout`.
- **[Risk] Large `--styles` payload on rainbow/gradient screens** → Only emit spans that have non-default styling and merge adjacent identical-style cells on the same row.
