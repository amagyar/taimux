# Proposal

## Why

Two key security and portability gaps remain ahead of `v0.2.0`: full container containment (`sandbox.containment: full`) is currently enabled and verified only for `podman` on macOS (while Linux `podman` and `docker` remain gated off), and CI supply-chain hardening (`step-security/harden-runner`) is currently running in `audit` mode pending real egress observations and follow-up on OpenSSF Scorecard and `bestpractices.dev` findings.

## What Changes

- **Full-Containment Platform Expansion:**
  - Verify and enable `podman` on Linux and `docker` on Linux in the full-containment capability gate, backed by live Linux conformance tests running on GitHub Actions `ubuntu-latest` runners covering read-only rootfs, private `/tmp` & `/run/taimux`, host-socket denial, interactive/watch PTY proxy, and double-fork/`setsid()` daemon teardown. Keep `docker` on macOS gated off until verified by a local macOS Docker conformance run.
  - Add Linux pre-launch workspace socket masking (bind-mounting `/dev/null` read-only over existing `S_IFSOCK` files under mounted workspace/writable paths) so shared-kernel Linux containers cannot connect to pre-existing host Unix domain sockets in the workspace, and document the shared-kernel post-launch caveat in `docs/THREAT_MODEL.md`.
  - Update the full-containment support matrix in `README.md` to reflect newly verified Linux `podman` and `docker` combinations.
- **CI Supply-Chain Hardening & OpenSSF Compliance:**
  - Tighten `step-security/harden-runner` `egress-policy` from `audit` to `block` with explicit `allowed-endpoints` across CI workflows (`.github/workflows/security.yml`, `.github/workflows/release.yml`, `.github/workflows/scorecard.yml`, and new `.github/workflows/codeql.yml`).
  - **Observed `harden-runner` finding (Chrome background egress):** `internal/recorder/replay_test.go` launches `google-chrome --headless=new` without disabling background networking or component updates, triggering outbound calls to `clients2.googleusercontent.com:443`, `edgedl.me.gvt1.com:80`, `redirector.gvt1.com:80`, and rotating `rr*---sn-*.gvt1.com:80/443` CDN hosts. Pass `--disable-background-networking`, `--disable-component-update`, and `--no-first-run` (and host-resolver isolation if needed) in `replay_test.go` so browser replay verification stays offline instead of allowlisting dynamic `gvt1.com` CDN hosts.
  - Address actionable findings from the first live OpenSSF Scorecard run on `main` (5.7/10):
    - `Token-Permissions` (0 -> 10): set top-level `permissions: contents: read` in `.github/workflows/release.yml` and move `contents: write`, `id-token: write`, and `attestations: write` to `jobs.release.permissions`.
    - `SAST` (0 -> 10): add SHA-pinned `.github/workflows/codeql.yml` analyzing Go with `harden-runner`.
    - `Fuzzing` (0 -> 10): add native Go fuzz targets (`func Fuzz*(f *testing.F)`) covering untrusted input parsers.
    - `Signed-Releases` (8 -> 10): add SHA-pinned `actions/attest-build-provenance` in `.github/workflows/release.yml` for release artifacts.
    - `License` (9 -> 10): normalize `LICENSE` to canonical OSI Apache-2.0 text.
  - Close remaining `bestpractices.dev` (project `17765`) baseline criteria.

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-containment`: Expand verified full-containment support beyond macOS `podman` to Linux `podman` and Linux `docker` backends with pre-launch Linux workspace socket masking and live CI conformance verification.
- `package-distribution`: Tighten CI egress enforcement (`harden-runner` `block` policy with explicit `allowed-endpoints`), move release write permissions to job scope, add CodeQL SAST, Go fuzz targets, build provenance attestations, and canonical OSI Apache-2.0 license text.

## Impact

- Containment runtime, capability gate & conformance: `internal/sandbox/`, `internal/tmux/`, `internal/mcp/`, `internal/recorder/`, `cmd/taimux/containment_test.go`, `containers/Containerfile`.
- CI workflows & integrity tests: `.github/workflows/security.yml`, `.github/workflows/release.yml`, `.github/workflows/scorecard.yml`, `.github/workflows/codeql.yml`, `cmd/taimux/release_integrity_test.go`.
- Offline test & fuzzing: `internal/recorder/replay_test.go`, native Go `*_fuzz_test.go` targets.
- Licensing & documentation: `LICENSE`, `README.md` (full-containment support matrix), `docs/THREAT_MODEL.md`.
