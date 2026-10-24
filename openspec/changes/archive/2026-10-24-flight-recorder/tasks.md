# Tasks

## 1. Recording Configuration & Event Logger (`sandbox-and-config` & `session-recording`)

- [x] 1.1 Add `RecordingConfig` (`enabled`, `output_dir`, `interval_ms`) and CLI overrides to `internal/config/config.go` and verify hierarchical config merging in `internal/config/config_test.go`.
- [x] 1.2 Implement `internal/recorder/recorder.go` managing `<output_dir>/<session>/meta.json`, `events.jsonl` append-only logging with monotonic `elapsed_ms` timestamps, and differential PNG frame storage (`frames/*.png`), and verify with unit tests in `internal/recorder/recorder_test.go`.

## 2. Differential Sampler & Action Hooks (`session-recording`)

- [x] 2.1 Implement the differential viewport sampler (`RunSampler`) in `internal/recorder/sampler.go` that hashes `(CursorX, CursorY, ANSI)` at `interval_ms` ticks and writes frames only when the screen changes, and verify in `internal/recorder/recorder_test.go` that multi-step updates produce time-accurate intermediate frames while idle periods write zero duplicate frames.
- [x] 2.2 Wire `--record` / `--record-dir` on `taimux start`, the hidden `__record-daemon` background sampler, and action event recording on `start`/`exec`/`send`/`click`/`scroll`/`capture` in `cmd/taimux/main.go`, and verify with CLI integration tests in `cmd/taimux/main_test.go`.

## 3. Timeline Inspection (`taimux log`) & Standalone HTML Replay (`taimux replay`)

- [x] 3.1 Implement `taimux log <name>` (`--format text|json`) and `taimux replay <name> --html <path>` in `internal/recorder/replay.go` and `cmd/taimux/main.go` generating a self-contained HTML player with real-time `elapsed_ms` delta scheduling, `1x`/`2x`/`4x` speed controls, and idle-pause capping, update `README.md`, and verify in `internal/recorder/recorder_test.go` and `cmd/taimux/main_test.go`.
