# Proposal

## Why

The release pipeline (`.goreleaser.yaml` and `.github/workflows/release.yml`) currently publishes `checksums.txt` alongside GitHub Release archives without SBOMs or cryptographic signatures — sharing the same trust root as the artifacts themselves — and uses unpinned major action tags (`@v4`, `@v5`, `@v6`) with `id-token: write` and `contents: write` (`REVIEW.md` §4). Because `release.yml` already grants OIDC `id-token: write` for npm provenance, we can add keyless Sigstore cosign signatures, CycloneDX/SPDX SBOMs, and SHA-pinned workflow hardening before tagging the first release.

## What Changes

- Configure GoReleaser `sboms:` (e.g., `syft` SPDX/CycloneDX SBOMs per archive) and keyless Sigstore `signs:` (`cosign sign-blob --yes --output-signature ... --output-certificate ...` on `checksums.txt`) in `.goreleaser.yaml`.
- Install `syft` and `cosign` in `.github/workflows/release.yml` (via pinned official installer actions), pin all third-party GitHub Actions to full commit SHAs with version comments, and set `persist-credentials: false` on `actions/checkout`.
- Document verification instructions (`cosign verify-blob` + `shasum -a 256 -c checksums.txt`) for release consumers.

## Capabilities

### New Capabilities

### Modified Capabilities
- `package-distribution`: Modify "GoReleaser and Homebrew Tap release configuration" to require SBOM generation, keyless cosign signing of `checksums.txt`, and SHA-pinned release workflow actions with `persist-credentials: false`.

## Impact

- `.goreleaser.yaml`: Add `sboms:` and `signs:` blocks.
- `.github/workflows/release.yml`: Pin all actions to commit SHAs, set `persist-credentials: false`, install `cosign` and `syft`.
- `cmd/taimux/` or `scripts/`: Config validation tests (e.g., `goreleaser check` / YAML schema assertions).
