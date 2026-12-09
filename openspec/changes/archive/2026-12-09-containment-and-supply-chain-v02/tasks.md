# Tasks

## 1. Linux Full-Containment Runtime & Socket Masking

- [x] 1.1 Implement Linux pre-launch workspace socket masking in `internal/sandbox/container.go` (discover existing `fs.ModeSocket` files under mounted host directories, skipping symlinks and `.git`, and append read-only `--mount type=bind,src=/dev/null,dst=<guestSocketPath>,ro` masks) and verify with unit tests in `internal/sandbox/container_test.go` (`go test ./internal/sandbox/...`).
- [x] 1.2 Parameterize the 5 live full-containment conformance tests (`internal/sandbox/container_test.go`, `internal/tmux/contained_live_test.go`, `cmd/taimux/containment_test.go`, `internal/mcp/containment_test.go`, `internal/recorder/contained_sampler_test.go`) to select engine/image via `TAIMUX_CONFORMANCE_ENGINE` and `TAIMUX_CONFORMANCE_IMAGE` instead of hardcoding `darwin` + `podman`, and verify `go test ./...` passes locally without regressions.
- [x] 1.3 Enable `podman/linux` and `docker/linux` (for `AllowNetwork: false` and `true`) in `DefaultCapabilityMatrix` in `internal/sandbox/engine.go` (keeping `docker/darwin` disabled/unverified), update `internal/sandbox/engine_test.go`, and verify `go test ./internal/sandbox/...` passes.
- [x] 1.4 Update the full-containment support matrix in `README.md` (marking macOS `podman`, Linux `podman`, and Linux `docker` as verified/enabled and macOS `docker` as disabled/unverified) and document the Linux shared-kernel post-launch workspace socket caveat in `docs/THREAT_MODEL.md`.

## 2. Linux Container Conformance CI & Offline Replay Tests

- [x] 2.1 Add offline flags (`--disable-background-networking`, `--disable-component-update`, `--no-first-run`, `--disable-sync`, `--metrics-recording-only`, and `--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE localhost`) to `verifyReplayInHeadlessChrome` in `internal/recorder/replay_test.go` and verify `go test -v ./internal/recorder/...` passes.
- [x] 2.2 Add a `linux-containment` matrix job (`engine: [docker, podman]`) on `ubuntu-latest` to `.github/workflows/security.yml` that builds `containers/Containerfile` and runs all 5 live conformance tests with `TAIMUX_CONFORMANCE_ENGINE` and `TAIMUX_CONFORMANCE_IMAGE`, and verify workflow YAML syntax and test expectations with `go test ./cmd/taimux/...`.

## 3. OpenSSF Scorecard & Supply-Chain Hardening

- [x] 3.1 Normalize `LICENSE` to exact canonical OSI Apache License 2.0 text and verify `TestApacheLicenseConsistency` in `cmd/taimux/release_integrity_test.go` passes.
- [x] 3.2 Scope permissions in `.github/workflows/release.yml` to read-only at top level (`permissions: contents: read`) with `contents: write`, `id-token: write`, and `attestations: write` on `jobs.release.permissions`, and add SHA-pinned `actions/attest-build-provenance` for release archives and `checksums.txt`; update `TestReleaseWorkflowSupplyChainHardening` in `cmd/taimux/release_integrity_test.go` and verify it passes.
- [x] 3.3 Add SHA-pinned `.github/workflows/codeql.yml` analyzing Go with top-level read-only permissions, job-level `security-events: write`, and `step-security/harden-runner`, and add workflow integrity assertions in `cmd/taimux/release_integrity_test.go` (`go test ./cmd/taimux/...`).
- [x] 3.4 Add native Go fuzz targets (`func Fuzz*(f *testing.F)`) covering untrusted input parsers (config/policy parsing and terminal/ANSI sanitization) and verify `go test ./...` executes all seed corpora cleanly and `go test -fuzz=. -fuzztime=5s` runs without panics.
- [x] 3.5 Switch `step-security/harden-runner` from `egress-policy: audit` to `egress-policy: block` with minimal per-job `allowed-endpoints` across `.github/workflows/security.yml`, `.github/workflows/scorecard.yml`, `.github/workflows/codeql.yml`, and `.github/workflows/release.yml`, and update `TestAllWorkflowsSupplyChainHardening` in `cmd/taimux/release_integrity_test.go` to require `block` mode and non-empty `allowed-endpoints` (`go test ./cmd/taimux/...`).

## 4. End-to-End Verification & OpenSSF Best Practices Follow-Up

- [x] 4.1 Run full local verification (`go test ./...`, `go test -race ./internal/app ./internal/tmux ./internal/mcp ./internal/recorder ./cmd/taimux`, `go vet ./...`) and confirm all suites pass.
- [x] 4.2 Verify the PR/push run on GitHub Actions confirms `security.yml` (`native` + `linux-containment` for `docker` and `podman`), `codeql.yml`, and `scorecard.yml` all pass under `harden-runner` `block` mode, and record the updated Scorecard score and `bestpractices.dev` (project `17765`) baseline status.
