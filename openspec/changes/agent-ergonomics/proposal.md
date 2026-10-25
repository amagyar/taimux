# Proposal

## Why

Real-world agent runs driving full-screen TUIs (such as `opencode`) surfaced key ergonomic friction points: `--wait-for` immediately matches stale text from earlier turns before the TUI updates, `--settle` returns a blank screen when a slow TUI takes several seconds to render its first frame, agents lack a clean `wait` command or scrollback inspection (`--scrollback`), and agents must choose between plain unstyled text (missing color-only selection/focus/error states) or full-viewport PNGs (costly in image tokens and missing path feedback in text mode).

## What Changes

- **Change-aware `--wait-for-new` and non-blank `--settle`**:
  - Add `--wait-for-new <regex>` (and baseline snapshot tracking on `send`, `click`, and `scroll`) so pattern matching only succeeds after the viewport content or match count advances beyond the pre-action state.
  - Update `--settle <duration>` so stability timing does not complete on a completely blank viewport while an application is still initializing.
- **Intentional `taimux wait` command**:
  - Add `taimux wait <name> [--for <duration>] [--wait-for <regex>] [--wait-for-new <regex>] [--settle <duration>]` so agents can pause or synchronize explicitly without faking regex timeouts, recording a `"wait"` event in `events.jsonl` when recording is active.
- **Scrollback and styled text span capture (`--scrollback` and `--styles`)**:
  - Add `--scrollback <lines>` to `taimux capture` to include up to `N` scrollback lines above the visible viewport.
  - Add `--styles` to `taimux capture` to output compact styled text spans (`fg`, `bg`, `bold`, `inverse`, `underline`) per line/run so agents can inspect active tabs, selected rows, and error colors in text/JSON without image token overhead.
- **Screenshot path reporting, `--region` cropping, and `--scale`**:
  - Print the saved screenshot file path and pixel/cell dimensions in `--format text` output whenever `--screenshot` is used.
  - Add `--region <col>,<row>,<w>,<h>` (0-based cell crop) and `--scale <float>` to screenshot generation across CLI and MCP tools so agents can inspect a specific dialog or status bar at a readable resolution.
- **MCP tool updates**:
  - Expose `taimux_wait` and extend `taimux_capture`, `taimux_send`, and `taimux_mouse` with `wait_for_new`, `scrollback`, `styles`, `region`, and `scale`.

## Capabilities

### New Capabilities
*(none)*

### Modified Capabilities
- `agent-interaction`: Add `--wait-for-new`, non-blank `--settle` initialization handling, `taimux wait`, `--scrollback <lines>`, `--styles` styled span capture, and text-mode screenshot path reporting.
- `terminal-screenshot`: Add `--region <col>,<row>,<w>,<h>` cell-region cropping and `--scale <factor>` image scaling.
- `mcp-server`: Add `taimux_wait` and extend `taimux_capture`, `taimux_send`, and `taimux_mouse` schemas with the new waiting, scrollback, style, and screenshot region/scale parameters.

## Impact

- `internal/tmux/send.go` — Baseline snapshot comparison for `--wait-for-new`, non-blank frame gate for `--settle`, `--scrollback` capture, and `--styles` ANSI span extraction.
- `internal/render/png.go` & `internal/render/ansi.go` — Reusable styled-span parser, `--region` cell sub-grid cropping, and `--scale` image resizing.
- `cmd/taimux/main.go` — New `taimux wait` subcommand, new flags (`--wait-for-new`, `--scrollback`, `--styles`, `--region`, `--scale`), and screenshot path footer in text output.
- `internal/mcp/server.go` — `taimux_wait` tool and updated input schemas for `taimux_capture`, `taimux_send`, and `taimux_mouse`.
