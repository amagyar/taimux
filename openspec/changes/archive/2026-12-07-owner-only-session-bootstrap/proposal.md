# Proposal

## Why

On multi-user Linux hosts, unrestricted `zsh` sessions write their no-history `ZDOTDIR` bootstrap shim to the shared path `/tmp/taimux-zdotdir` (`filepath.Join(os.TempDir(), "taimux-zdotdir")`) without checking directory ownership, symlink status, or permissions (`REVIEW.md` finding `F3`). Another local user can pre-create `/tmp/taimux-zdotdir` with mode `0777` and replace `.zshenv` before `zsh` starts, achieving arbitrary code execution as the victim in every unrestricted session.

## What Changes

- Relocate unrestricted `zsh` bootstrap shim storage from shared `os.TempDir()/taimux-zdotdir` to owner-verified private storage (under `stateRoot()` / `privateDirectory()` or `$XDG_RUNTIME_DIR/taimux/zdotdir` verified with `privateDirectory`).
- Make `ensureZshNoHistoryShimAt` verify directory ownership, non-symlink status, and `0700` mode (via `privateDirectory`) and write shim files via `os.OpenRoot` with atomic replace, failing closed when the target directory is not owned by the current user or is group/world-accessible.
- Propagate shim validation/creation errors cleanly instead of silently ignoring unsafe directories (or skip `ZDOTDIR` injection only when explicitly safe; fail closed on unsafe pre-existing bootstrap directories).

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-management`: Add requirement that session shell bootstrap files (such as `ZDOTDIR` shims) live in owner-verified private storage and fail closed when an existing bootstrap directory is not owner-only.

## Impact

- `internal/tmux/session.go`: Update unrestricted `shimDir` selection and harden `ensureZshNoHistoryShimAt` using `privateDirectory` and `os.OpenRoot`.
- `internal/tmux/`: Unit tests verifying owner-only storage, rejection of symlinks and group/world-writable directories, and normal `zsh` session startup.
