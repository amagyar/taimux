# Tasks

## 1. GoReleaser SBOM and Keyless Cosign Configuration

- [ ] 1.1 Add `sboms:` (per-archive `syft`) and keyless `signs:` (`cosign sign-blob` on `checksums.txt` emitting `.sig` and `.pem`) to `.goreleaser.yaml`; verify configuration validity with `goreleaser check` (if installed) and a Go test asserting the required `.goreleaser.yaml` blocks.

## 2. Release Workflow Supply-Chain Hardening

- [ ] 2.1 Update `.github/workflows/release.yml` to pin every `uses:` action to a full 40-character commit SHA (with version comment), set `persist-credentials: false` on `actions/checkout`, and install `cosign` and `syft` before the GoReleaser step; verify with a Go test inspecting `.github/workflows/release.yml` for SHA-pinned actions and `persist-credentials: false`.
- [ ] 2.2 Document release signature and checksum verification (`cosign verify-blob` + `shasum -a 256 -c checksums.txt`) in `README.md` or `SECURITY.md` and verify the documented flags match `.goreleaser.yaml`.
