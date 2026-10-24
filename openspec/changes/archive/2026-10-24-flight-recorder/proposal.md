# Proposal

## Why

When an AI coding agent executes a multi-step sequence of commands and TUI interactions inside a `taimux` session, human operators only see the final viewport state if they were not actively attached in watch mode. Adding an opt-in, time-accurate flight recorder lets developers inspect every intermediate visual frame, command, exit code, and timing delta after the fact via CLI logs or a standalone HTML player.

## What Changes

- **Opt-In Session Flight Recording (`taimux start --record`)**: Add `--record` on `taimux start` (and `recording.enabled` in `.taimux.yaml`) to record an `events.jsonl` action log alongside differential PNG frames sampled at 100ms intervals whenever the viewport changes, preserving exact `elapsed_ms` timestamps.
- **Session Timeline Inspection (`taimux log`)**: Add `taimux log <name>` (supporting `--format text|json`) to list recorded agent events, commands, exit codes, durations, and frame paths.
- **Time-Accurate Standalone HTML Replay (`taimux replay`)**: Add `taimux replay <name> --html <output.html>` to generate a self-contained HTML player that plays back frames according to their real `elapsed_ms` deltas with `1x`/`2x`/`4x` speed controls, idle-pause capping, and interactive step scrubbing.

## Capabilities

### New Capabilities
- `session-recording`: Opt-in differential screen frame sampling, structured action event logging (`events.jsonl`), `taimux log` timeline inspection, and `taimux replay --html` time-accurate playback generation.

### Modified Capabilities
- `sandbox-and-config`: Add `recording` configuration block (`enabled`, `output_dir`, `interval_ms`) to hierarchical YAML config and CLI overrides.

## Impact

- **Codebase**: Adds `internal/recorder` package (`recorder.go`, `sampler.go`, `replay.go`, and tests), updates `internal/config`, hooks action recording into `start`/`exec`/`send`/`capture`, and adds `log` and `replay` subcommands to `cmd/taimux/main.go`.
- **External Dependencies**: None (uses `taimux`'s built-in Go PNG rasterizer and standard library `html/template`).
