# Contributing to taimux

Thank you for your interest in contributing to `taimux`!

## Code of Conduct

All contributors and participants are expected to follow our [Code of Conduct](CODE_OF_CONDUCT.md).

## Security Issues

If you discover a security vulnerability, please do **not** open a public issue. Follow the private reporting process in [SECURITY.md](SECURITY.md).

## Development Prerequisites

- **Go 1.26+**
- **`tmux >= 3.2`** in `$PATH`
- **Python 3** (used by integration/security test helpers)
- Native sandbox tests additionally require macOS Seatbelt (`sandbox-exec`) or Linux Bubblewrap (`bwrap`) with user/PID/network namespaces and seccomp support.

## Running Tests & Checks

Before opening a pull request, run the standard verification suite:

```bash
go test ./...
go test -race ./internal/app ./internal/tmux ./internal/mcp ./internal/recorder ./cmd/taimux
go vet ./...
```

All tests use isolated session namespaces and disposable temporary files so they do not interfere with personal `tmux` sessions.

## Submitting Changes

1. Fork the repository and create a feature branch from `main`.
2. Keep changes focused, well-tested, and consistent with existing Go idioms and security boundaries documented in [`docs/THREAT_MODEL.md`](docs/THREAT_MODEL.md).
3. Ensure `go test ./...` and `go vet ./...` pass cleanly.
4. Open a pull request describing the motivation, changes, and verification performed.

## License

By contributing to `taimux`, you agree that your contributions will be licensed under the [Apache License 2.0](LICENSE).
