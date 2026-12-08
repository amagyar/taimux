# Proposal

## Why

Two key security and portability gaps remain ahead of `v0.2.0`: full container containment (`sandbox.containment: full`) is currently enabled and verified only for `podman` on macOS (while Linux `podman` and `docker` remain gated off), and CI supply-chain hardening (`step-security/harden-runner`) is currently running in `audit` mode pending real egress observations and follow-up on OpenSSF Scorecard and `bestpractices.dev` findings.

## What Changes

- **Full-Containment Platform Expansion:**
  - Verify and enable `podman` on Linux and `docker` (macOS and Linux) in the full-containment capability gate, backed by live conformance tests covering read-only rootfs, private `/tmp` & `/run/taimux`, host-socket denial, interactive/watch PTY proxy, and double-fork/`setsid()` daemon teardown.
  - Update the full-containment support matrix in `README.md` to reflect newly verified engine/OS combinations.
- **CI Supply-Chain Hardening & OpenSSF Compliance:**
  - Review initial `step-security/harden-runner` egress audit reports from `security.yml`, `release.yml`, and `scorecard.yml`, and tighten `egress-policy` from `audit` to `block` with explicit `allowed-endpoints` where stable.
  - Address actionable findings from the first live OpenSSF Scorecard run on `main` and close remaining `bestpractices.dev` (project `17765`) baseline criteria.

## Capabilities

### New Capabilities

### Modified Capabilities
- `session-containment`: Expand verified full-containment support beyond macOS `podman` to Linux `podman` and `docker` backends with conformance verification.
- `package-distribution`: Tighten CI egress enforcement (`harden-runner` allowlists / `block` policy) and satisfy remaining OpenSSF Scorecard and Best Practices criteria.

## Impact

- Containment runtime & capability gate: `internal/sandbox/`, `internal/tmux/`, `containers/Containerfile`, and conformance tests.
- CI workflows & integrity tests: `.github/workflows/security.yml`, `.github/workflows/release.yml`, `.github/workflows/scorecard.yml`, `cmd/taimux/release_integrity_test.go`.
- Documentation: `README.md` (full-containment support matrix), `docs/THREAT_MODEL.md`.
