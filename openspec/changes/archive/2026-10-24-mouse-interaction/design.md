# Design

## Context

`taimux` already renders terminal screenshots with a 0-based `(col, row)` coordinate `--ruler` and provides `taimux send` with `--settle` and `--wait-for` synchronization. See `proposal.md` for motivation and `specs/` for capability requirements.

## Goals / Non-Goals

**Goals:**
- Allow agents and CLI users to dispatch left/right/middle clicks, double-clicks, drags, and scroll wheel events using the exact 0-based `(col, row)` coordinates shown by `--ruler`.
- Validate coordinates against the target session's active `(cols, rows)` geometry before sending escape sequences.
- Reuse the existing post-action `--settle`, `--wait-for`, `--screenshot`, and `--ruler` pipeline from `send`/`capture`.

**Non-Goals:**
- Supporting legacy X10 (`\x1b[M...`) binary mouse encoding (limited to 223 columns); SGR 1006 (`\x1b[<...`) is the universal standard across modern TUI frameworks and supports arbitrary viewport dimensions.
- Pixel-level sub-cell mouse coordinates (terminal mouse protocols operate at character cell granularity).

## Decisions

### 1. SGR 1006 Mouse Protocol Encoding via `tmux send-keys -l`
- **Decision**: Encode mouse events as SGR 1006 CSI sequences (`\x1b[<Cb;Cx;CyM` for press/motion/wheel, `\x1b[<Cb;Cx;Cym` for release), converting 0-based `(col, row)` input into 1-based `Cx = col + 1` and `Cy = row + 1`, and inject them into the active pane using `tmux send-keys -t =<session>: -l <sequence>`.
- **Button Codes (`Cb`)**:
  - `left`: `0`, `middle`: `1`, `right`: `2`
  - Drag motion: `Cb + 32` (`32` for left drag, `33` for middle drag, `34` for right drag) with final byte `M`
  - Scroll wheel: `64` (scroll up), `65` (scroll down) with final byte `M`
- **Rationale**: `send-keys -l` writes literal bytes directly to the pane's PTY input stream without requiring an attached `tmux` client or enabling `tmux`'s own mouse interceptor (`set -g mouse on` would cause `tmux` itself to swallow mouse events rather than forwarding them to the TUI application in the pane).
- **Alternatives Considered**: `tmux send-keys -M` (rejected: `-M` only forwards a mouse event from a live interactive `tmux` client keybinding and cannot synthesize coordinates from an external CLI process).

### 2. Viewport Bounds Validation Before Dispatch
- **Decision**: Query the session's current `window_width` (`cols`) and `window_height` (`rows`) before sending mouse events and reject any `col < 0 || col >= cols || row < 0 || row >= rows` (including drag destination coordinates).
- **Rationale**: Prevents off-screen hallucinated coordinates from silently failing and gives the agent an immediate, actionable error with the valid viewport dimensions.

### 3. Unified `Client.Mouse` Method Behind CLI (`click`, `scroll`) and MCP (`taimux_mouse`)
- **Decision**: Implement `Client.Mouse(ctx, MouseOptions)` in `internal/tmux/mouse.go` that validates bounds, encodes and dispatches the SGR sequences (with a 25ms pause between double-click pairs or drag steps), and delegates to `Client.Capture` with `Settle`, `WaitFor`, and `Timeout`. Expose ergonomic `taimux click` and `taimux scroll` CLI subcommands and a single `taimux_mouse` MCP tool.
- **Rationale**: Keeps CLI subcommands intuitive for shell scripts while avoiding MCP tool proliferation.

## Risks / Trade-offs

- **[Risk] Target TUI has not enabled mouse reporting (e.g., plain `sh` prompt)** → **Mitigation**: Document that `click`/`scroll` target TUI applications that enable terminal mouse tracking; if sent to a raw shell with mouse mode off, the terminal driver may echo raw CSI characters.
- **[Risk] 0-based vs 1-based coordinate confusion** → **Mitigation**: `taimux --ruler` draws 0-based column (`0..Cols-1`) and row (`0..Rows-1`) indices; `taimux click` and `taimux scroll` accept 0-based coordinates and add `+1` internally when formatting SGR 1006 sequences.
