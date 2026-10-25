# Tasks

## 1. Change-Aware Waiting, Non-Blank Settle, Scrollback & Style Spans (`internal/tmux` & `internal/render`)

- [ ] 1.1 Update `CaptureOptions`, `SendOptions`, and `MouseOptions` in `internal/tmux/` to support `WaitForNew`, non-blank initial `--settle` gating, `Scrollback` lines (`capture-pane -S -<N>`), and `Styles` (`[]render.StyleSpan` extracted from `render.ParseANSI`), and verify unit tests pass for stale-match rejection, blank-screen settle waiting, scrollback capture, and style span extraction.

## 2. Screenshot Region Cropping & Scaling (`internal/render`)

- [ ] 2.1 Add `Region *CropRegion` (`col,row,w,h` in cells) and `Scale float64` to `render.RasterOptions` and `render.RenderPNG` in `internal/render/png.go` (including offset coordinate ruler labels when cropped), and verify unit tests confirm cropped and scaled PNG dimensions.

## 3. CLI (`taimux wait`, New Flags & Text-Mode Screenshot Path) and MCP (`taimux_wait` & Updated Tool Schemas)

- [ ] 3.1 Add `taimux wait <name>` (`--for`, `--wait-for`, `--wait-for-new`, `--settle`, `--timeout`), wire `--wait-for-new`, `--scrollback`, `--styles`, `--region`, and `--scale` flags on `capture`/`send`/`click`/`scroll`, print saved screenshot path and dimensions in `--format text` output, and verify CLI tests pass.
- [ ] 3.2 Add `taimux_wait` and extend `taimux_capture`, `taimux_send`, and `taimux_mouse` in `internal/mcp/server.go` with `wait_for_new`, `scrollback`, `styles`, `region`, and `scale`, update `README.md`, and verify MCP integration tests pass.
