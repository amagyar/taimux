# Design

## Context

See `proposal.md` for motivation. Currently:
- `tmux.Client.Send` in `internal/tmux/send.go` calls `sendKeys("-l", "--", *opts.Text)` immediately followed by `sendKeys("Enter")` with no configurable pause.
- `tmux.Client.Capture` supports `Settle`, `WaitFor`, and `WaitForNew` in its 25ms polling loop, all checking for presence or stability, with no inverse check for pattern disappearance.
- `--region` is parsed via `render.ParseCropRegion` in `cmd/taimux/main.go` and passed only to `render.RasterOptions` for PNG screenshots, never applied to `CaptureResult.Text`.
- `tmux.Client.Mouse` (`internal/tmux/mouse.go`) requires explicit 0-based `Col` and `Row` coordinates. (`CaptureResult` already serializes `cursor_x`, `cursor_y`, and `cursor_visible` in JSON, but TUIs often hide the hardware cursor or move focus to side panels.)

## Goals / Non-Goals

**Goals:**
- Add `--enter-delay` cleanly to `SendOptions` without changing default `0` behavior for existing callers.
- Add `--wait-for-gone` to the shared polling loop in `Capture` so `send`, `wait`, `capture`, `click`, and `scroll` all inherit it consistently.
- Add `--trim` and text-level `--region` cropping while keeping cursor coordinates pane-relative and pagination/continuation validation coherent.
- Add `--match` (with `--index` and `--offset`) to `click` / `taimux_mouse` with accurate terminal cell-column calculation (handling wide/Unicode characters properly).

**Non-Goals:**
- Changing the default `--enter-delay` away from `0` (keeps existing fast scripts/tests unchanged; users opt in with `--enter-delay 300ms` or config if later desired).
- Semantic/app-specific UI parsing (e.g., hardcoding `opencode` panel layouts); `--trim` and `--region` stay generic and terminal-agnostic.
- Modifying `cursor_x` / `cursor_y` JSON fields (they already exist on `CaptureResult`).

## Decisions

1. **`--enter-delay` timing and cancellation**
   - Validate `EnterDelay >= 0` before sending anything.
   - When `opts.Enter && opts.EnterDelay > 0` (and either `opts.Text != nil` or `len(opts.Keys) > 0`), sleep using `select { case <-ctx.Done(): return nil, ctx.Err(); case <-time.After(opts.EnterDelay): }` between the payload `sendKeys` and the `Enter` `sendKeys`.
   - Using context-aware wait ensures MCP cancellation interrupts the delay cleanly.

2. **`--wait-for-gone` semantics in `Capture` loop**
   - Compile `opts.WaitForGone` via `compileMultilineRegex` before dispatching any action (consistent with "Validation precedes terminal side effects").
   - In the poll loop: `goneSatisfied := gonePattern == nil || !gonePattern.MatchString(snap.Text)`.
   - Combined with existing conditions: `if patternMatched && newPatternMatched && goneSatisfied && settleSatisfied { ... }`.
   - Note: if the pattern is already absent on the first poll (and any `--settle` / `--wait-for` is also satisfied), `--wait-for-gone` returns immediately. For spinners that appear slightly after `send`, callers naturally pair `--wait-for-gone` with `--settle` (or `--wait-for`).

3. **Text-level `--region` and `--trim` pipeline**
   - Apply text-level `--region col,row,w,h` to the visible viewport lines (splitting lines and slicing by terminal display width / cell columns using `mattn/go-runewidth` or the existing width logic in `internal/render/`), validating against `(res.Cols, res.Rows)` via existing `render.ParseCropRegion` / `app.ValidateScreenshot` bounds checks.
   - Reject `--region` combined with `--scrollback > 0` (or define `--region` as viewport-only and reject ambiguity with `--scrollback` / `--cursor` continuations) so row coordinates stay unambiguous.
   - `--trim` runs after optional `--region` cropping: drop any line where removing whitespace and Unicode box-drawing / block-border / ASCII border characters (`─│┌┐└┘├┤┬┴┼═║╔╗╚╝╠╣╦╩╬╭╮╯╰━┃┏┓┗┛┠┨┯┷┿▀▄█▌▐░▒▓`, `-`, `=`, `+`, `|`, `_`) leaves an empty string. Keep original content lines unmodified (do not strip leading indentation or interior borders from lines that contain real text).
   - Keep `CaptureResult.CursorX`, `CursorY`, `Cols`, `Rows` pane-relative, matching the existing `agent-interaction` spec.

4. **Regex-targeted `click --match` coordinate resolution**
   - Validate `--match` regex and `--index >= 0` before any terminal action; reject combining `--match` with positional `<col> <row>` (or in MCP, reject combining `match` with explicit `col`/`row`).
   - Capture the current visible viewport (`scrollback: 0`), iterate line-by-line (0-based `row`) finding regex matches in order until reaching `matchIndex`.
   - Convert the match's byte start offset within its line to a 0-based terminal cell column (display width of `line[:matchStart]`), apply `offsetCol` and `offsetRow`, then validate bounds with `ValidateMouseBounds` before dispatching SGR mouse sequences.
   - Perform match resolution and mouse injection under the session mutation lock so the click targets the observed screen atomically.

## Risks / Trade-offs

- **Risk**: Wide Unicode glyphs (CJK, emoji) shift cell columns relative to byte/rune offsets → **Mitigation**: Compute column positions using terminal cell display width (same grapheme/width handling already used in `internal/render/`), and add unit tests with wide characters and box-drawing prefixes.
- **Risk**: `--trim` could drop a line that only contains a literal `---` markdown divider a user wanted to see → **Mitigation**: `--trim` is strictly opt-in; default capture remains verbatim.
- **Risk**: In `send` + `--wait-for-gone`, if a TUI takes 50ms to render its spinner after `Enter`, the first poll at 25ms might see the spinner not yet drawn → **Mitigation**: Document pairing `--wait-for-gone` with `--settle` (e.g. `--wait-for-gone "Thinking" --settle 500ms`) or `--wait-for` when there is a startup lag before the spinner appears.
