# Tasks

## 1. Harden Zsh Bootstrap Directory and File Writes

- [ ] 1.1 Update `internal/tmux/session.go` so unrestricted `zsh` sessions resolve their `zdotdir` under the owner-verified state root (`stateRoot()` / `c.stateDirectory`) instead of `filepath.Join(os.TempDir(), "taimux-zdotdir")`, and harden `ensureZshNoHistoryShimAt` with `privateDirectory` + `os.OpenRoot` atomic writes; verify with unit tests in `internal/tmux/` that normal creation succeeds with `0700` dir and `0600` files.
- [ ] 1.2 Add negative security tests in `internal/tmux/` verifying `ensureZshNoHistoryShimAt` fails closed when the target directory is a symlink, has group/world permissions (`0755`/`0777`), or contains a pre-planted symlinked `.zshenv`, and verify `go test ./internal/tmux/...` passes.
