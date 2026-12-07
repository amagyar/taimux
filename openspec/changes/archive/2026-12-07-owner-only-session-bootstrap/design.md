# Design

## Context

See `proposal.md` for motivation (`REVIEW.md` finding `F3`). Protected sessions already place `zdotdir` inside `c.record.RunDir` (under owner-verified `/tmp/taimux-run-<uid>/`). Unrestricted sessions fall back to `filepath.Join(os.TempDir(), "taimux-zdotdir")` in `internal/tmux/session.go:94`, and `ensureZshNoHistoryShimAt` calls `os.MkdirAll` and `os.WriteFile` without verifying owner, symlink status, or mode.

## Goals / Non-Goals

**Goals:**
- Use `privateDirectory` (`internal/tmux/registry.go:135-152`) to verify owner, non-symlink status, and `0700` mode for all `zdotdir` bootstrap directories.
- Store unrestricted session `zdotdir` under `stateRoot()` (e.g. `filepath.Join(stateRoot, "zdotdir")`, respecting `c.stateDirectory` in tests) so it is isolated per-UID even on multi-user Linux hosts.
- Write shim files inside the verified directory using `os.OpenRoot` so symlinks inside the directory cannot redirect writes.

**Non-Goals:**
- Changing the content of `.zshenv`, `.zprofile`, `.zshrc`, or `.zlogin`.
- Modifying contained (`full`) sessions, which do not use the host `ZDOTDIR` shim.

## Decisions

1. **Reuse `stateRoot()` / `privateDirectory()` for unrestricted `zdotdir`**
   - Resolve the unrestricted shim directory via `c.stateRoot()` (or `stateRoot()`) + `"zdotdir"`, then validate both parent and leaf with `privateDirectory()`.
   - *Rationale:* Reuses the exact same owner/mode/non-symlink verification already tested and trusted for the session registry, works identically on macOS and Linux, and respects `c.stateDirectory` in unit tests.
   - *Alternative considered:* Using `$XDG_RUNTIME_DIR` only. Rejected as primary because `$XDG_RUNTIME_DIR` is often unset on macOS and headless/CI Linux hosts; `stateRoot()` is always available and per-UID.

2. **Use `os.OpenRoot` inside `ensureZshNoHistoryShimAt`**
   - Open the verified directory with `os.OpenRoot(verifiedDir)` and write each dotfile via atomic temp-file + `Rename` (or `O_NOFOLLOW` / root-scoped write) with `0600` permissions.
   - Remove the unused `ensureZshNoHistoryShim()` wrapper (or route it through `stateRoot()`).

## Risks / Trade-offs

- [Risk] An existing legacy `/tmp/taimux-zdotdir` left behind from an older version → Mitigation: harmlessly ignored; new sessions never read or write `/tmp/taimux-zdotdir`.
