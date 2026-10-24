# Design

## Context

`taimux` is a greenfield Go project (`go 1.27+`) targeting macOS and Linux environments where `tmux` (`>= 3.2`) is installed in `$PATH` (or configured via `.taimux.yaml`). See `proposal.md` for motivation and `specs/` for capability requirements.

The system must serve two audiences simultaneously:
1. **AI Coding Agents / Harnesses** (via CLI commands or `taimux mcp` over stdio) that need synchronous command execution (`exec`), reliable TUI keystroke driving (`send`), and sub-20ms visual + textual state inspection (`capture`).
2. **Human Developers** who need to observe or intervene in agent terminal sessions (`taimux attach -w` or `taimux attach`) without corrupting the agent's terminal geometry or injecting accidental keystrokes.

## Goals / Non-Goals

**Goals:**
- Single self-contained Go binary requiring only `tmux` at runtime.
- Sub-20ms native Go ANSI-to-PNG terminal screenshot rendering with procedural TUI primitives and automatic Nerd Font resolution.
- Zero-polling synchronous command completion detection (`taimux exec`) via `tmux wait-for`.
- Read-only, size-locked human watch mode (`taimux attach -w`) with a dedicated emergency kill hotkey.
- Pluggable, config-driven process sandboxing (`seatbelt` on macOS, `bwrap` on Linux, `docker`, or custom command wrapper).

**Non-Goals:**
- Replacing `tmux` with a custom background PTY daemon in v1 (though the `tmux` binary resolver is abstracted to allow future embedded static `tmux` extraction).
- Supporting native Windows (`cmd.exe` / PowerShell) outside of WSL2.
- Full terminal video recording/streaming in v1 (focus is on fast discrete state & PNG capture).

## Decisions

### 1. Isolated `tmux` Server Socket & Manual Window Geometry
- **Decision**: Execute all `tmux` commands against `-L taimux -f /dev/null` (configurable socket name) and configure every session window with `set-option -t <session> window-size manual` and explicit `resize-window -x <cols> -y <rows>`.
- **Rationale**: Prevents the user's personal `~/.tmux.conf` plugins, custom prefix keys, or attached terminal window sizes from mutating the agent's terminal behavior or viewport dimensions.
- **Alternatives Considered**: Using the default `tmux` server socket (rejected: collides with user sessions and inherits unpredictable user configs).

### 2. Dual Interaction Primitives: `exec` (Wait-Channel Protocol) vs `send` (Settle Detector)
- **Decision**:
  - `taimux exec <name> "<cmd>"` wraps the shell command with unique start/end boundary markers and signals completion via `tmux wait-for -S taimux-exec-<uuid>` while writing `$?` to a state marker. `taimux` blocks on `tmux wait-for -L / wait-for` (with context timeout) and extracts only lines between the start and end markers.
  - `taimux send <name> <keys...>` injects raw keys via `tmux send-keys` and uses a high-frequency viewport digest loop (`capture-pane -p` + cursor coordinates every 25ms) until the digest stays constant for `--settle` (e.g., 250ms) or matches `--wait-for <regex>`.
- **Rationale**: Shell commands need deterministic exit codes and isolated stdout/stderr, whereas full-screen TUIs (`vim`, `lazygit`, `htop`, interactive prompts) do not return to a shell prompt and require visual/screen stability detection.
- **Alternatives Considered**: Polling the shell prompt string for `exec` (rejected: brittle when prompts change or commands output prompt-like text).

### 3. Native Go Cell Grid Rasterizer Instead of `charmbracelet/freeze`
- **Decision**: Build an internal Go package (`internal/render`) that parses `tmux capture-pane -e -p` ANSI output into a 2D cell grid (`cols x rows`) and renders directly to an `image.RGBA` buffer with an in-memory glyph bitmap cache (`map[glyphKey]*image.Alpha`).
- **Rationale**: `freeze` constructs a massive XML/SVG DOM and runs `resvg` inside a `wazero` WebAssembly VM, taking 1.5–4+ seconds on large screens and failing to resolve local Nerd Font symbols. Direct cell blitting in Go takes ~5–15ms and eliminates external binary dependencies.
- **Alternatives Considered**: Shelling out to `freeze` (rejected as primary engine due to multi-second latency on large screens and lack of font fallback chain).

### 4. Four-Stage Glyph & Font Resolution Pipeline
- **Decision**: Resolve each cell's rune in 4 stages:
  1. **Procedural Primitives**: Draw Box Drawing (`U+2500`–`U+257F`), Block Elements (`U+2580`–`U+259F`), Braille (`U+2800`–`U+28FF`), and Powerline arrows (`U+E0B0`–`U+E0B3`) mathematically to exact cell pixel bounds.
  2. **Local Nerd Font / Terminal Font Discovery**: Check `.taimux.yaml` font override, then scan standard OS font directories (`~/Library/Fonts`, `/Library/Fonts`, `~/.local/share/fonts`, `/usr/share/fonts`) for `*NerdFontMono*.ttf` or configured terminal font families.
  3. **Embedded Base + Nerd Symbols Fallback**: Embed a compact monospace TTF (`gomono` / `gomonobold`) paired with a built-in Nerd Symbols PUA icon fallback renderer so Private Use Area icons (folders, files, git branches, status symbols, and devicons) render cleanly even in bare headless containers without external font files.
  4. **OS System Font Fallback**: Query standard OS fallback fonts if a glyph is still unmapped.
- **Rationale**: Guarantees pixel-perfect TUI borders and status bars while supporting Nerd Font icons both on developer laptops and in minimal CI/container environments.

### 5. Watch Mode (`taimux attach -w`) Architecture
- **Decision**: Implement `taimux attach -w <name>` by attaching a `tmux` client with read-only and size-ignoring flags (`attach-session -t <name> -r -f read-only,ignore-size`), enabling a custom `taimux` status bar HUD on that session (`[TAIMUX WATCH] <name> | [q/C-b d] Detach | [C-k] EMERGENCY KILL`), binding `C-k` in the root keytable to `kill-session -t <name>`, and cleaning up the HUD and `C-k` binding when the watch client detaches.
- **Rationale**: Leverages native `tmux` read-only client isolation (`ignore-size` + `read-only`) while giving the human operator a single-keypress kill switch.

### 6. Package Architecture
```text
cmd/taimux/          # CLI entrypoint (Cobra commands: start, ls, kill, exec, send, capture, attach, doctor, mcp)
internal/
  config/            # Hierarchical YAML config loader (~/.config/taimux/config.yaml + .taimux.yaml)
  tmux/              # Isolated tmux -L client, session manager, wait-for exec protocol, settle poller
  sandbox/           # Sandbox driver interface + seatbelt (macOS), bwrap (Linux), docker, custom implementations
  render/            # ANSI VT parser -> CellGrid, 4-stage font loader, procedural primitives, cursor/ruler overlay, PNG encoder
  mcp/               # Stdio MCP server wrapping tmux + render services
```

## Risks / Trade-offs

- **[Risk] Interactive commands run via `taimux exec` hang waiting for input** → **Mitigation**: Enforce a default configurable `--timeout` on `exec` (e.g., 30s) that returns partial captured output and advises the agent to either pass non-interactive flags or use `taimux send` to answer the prompt.
- **[Risk] Embedded font assets increase binary size** → **Mitigation**: Embed only a single regular/bold monospace face (`gomono`/`gomonobold`) plus a built-in procedural Nerd Symbols PUA fallback renderer, keeping the total binary size compact (~5MB).
- **[Risk] macOS `sandbox-exec` is marked deprecated by Apple** → **Mitigation**: Keep the sandbox driver behind a clean `SandboxDriver` interface (`WrapCommand(cmd []string, policy Policy) ([]string, error)`) so it works today with `sandbox-exec` on macOS and `bwrap` on Linux, and can easily support container/VM backends.
