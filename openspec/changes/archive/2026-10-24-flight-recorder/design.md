# Design

## Context

`taimux` mediates all agent terminal actions (`start`, `exec`, `send`, `click`, `scroll`, `capture`) and renders 120x36 PNG screenshots in ~10ms. See `proposal.md` for motivation and `specs/` for capability requirements.

## Goals / Non-Goals

**Goals:**
- Opt-in per-session recording (`--record` or `recording.enabled: true`) with zero overhead when disabled.
- Time-accurate visual capture: a 2-second operation that updates the screen multiple times must produce intermediate frames with exact `elapsed_ms` offsets rather than collapsing into just start/end snapshots.
- Self-contained HTML replay export (`taimux replay <name> --html <file>`) that requires no external server or assets.

**Non-Goals:**
- Encoding H.264/MP4 video via `ffmpeg` (would introduce a heavy external dependency and blurry text compression compared to crisp indexed PNG frames).
- Recording sessions by default without user opt-in.

## Decisions

### 1. Recording Directory Layout & `events.jsonl` Schema
- **Decision**: Store each recorded session under `<recording.output_dir>/<session>/` (e.g., `.taimux/recordings/<session>/`) containing:
  - `meta.json`: Session name, `cols`, `rows`, `started_at` (RFC3339Nano), and Unix nano start timestamp (`start_unix_ms`).
  - `events.jsonl`: Append-only newline-delimited JSON records:
    ```json
    {"seq":1,"elapsed_ms":0,"timestamp":"...","type":"start","summary":"start dev (120x36)","frame":"frames/000001.png"}
    {"seq":2,"elapsed_ms":210,"timestamp":"...","type":"frame","summary":"screen update","frame":"frames/000002.png"}
    {"seq":3,"elapsed_ms":1850,"timestamp":"...","type":"exec","summary":"go test ./...","exit_code":0,"duration_ms":1840,"frame":"frames/000008.png"}
    ```
  - `frames/000001.png`, `frames/000002.png`, ...
- **Rationale**: Append-only JSONL is crash-safe: even if a session is emergency-killed via `Ctrl+K` or `taimux kill`, all events and frames up to that millisecond are intact on disk.

### 2. Background Differential Screen Sampler During Active Recording
- **Decision**: When `taimux start --record` starts a session, spawn a lightweight background sampler process (`taimux __record-daemon --socket <sock> --session <name> --dir <recDir> --interval <100ms>`) that polls `captureSnapshot` every `interval_ms` (default 100ms) while `HasSession` is true. It computes a fast SHA-256 digest of `(CursorX, CursorY, ANSI)` and **only** rasterizes a PNG frame and appends a `"type": "frame"` event when the digest differs from the previous frame.
- **Rationale**: Because `taimux` CLI commands are short-lived processes, a detached background sampler tied to the session's lifetime ensures continuous 10fps differential capture during multi-second commands or interactive TUI sessions, and automatically exits as soon as the `tmux` session terminates.
- **Alternatives Considered**: Capturing frames only at the end of `taimux exec` / `taimux send` (rejected: loses intermediate progress bars, scrolling output, and TUI animations during multi-second commands).

### 3. Real-Time Delta Scheduling in `taimux replay --html`
- **Decision**: Embed all recorded `events.jsonl` entries and base64-encoded `frames/*.png` images into a single standalone HTML file with a JavaScript playback loop that schedules the next frame after `Math.min((next.elapsed_ms - cur.elapsed_ms), maxIdleGapMs) / playbackSpeed`.
- **Rationale**: Preserves true wall-clock pacing (a 2-second animation plays over 2 seconds at `1x`) while letting the human viewer toggle `1x`/`2x`/`4x` speed, cap long idle pauses (e.g., >2s), or click any `exec`/`send`/`click` event in the timeline sidebar to jump directly to that frame.

## Risks / Trade-offs

- **[Risk] Long-running active sessions generate many frames** → **Mitigation**: Differential digest hashing ensures zero frames are written when the terminal is idle, and `png.BestSpeed` keeps each 120x36 frame around ~25–35KB.
- **[Risk] Orphaned sampler process if session is killed** → **Mitigation**: The sampler checks `client.HasSession(ctx, session)` on every tick and terminates immediately when the session no longer exists on the isolated `tmux` socket.
