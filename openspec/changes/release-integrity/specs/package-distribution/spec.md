# Spec Delta

## MODIFIED Requirements

### Requirement: GoReleaser and Homebrew Tap release configuration
The system SHALL provide a `.goreleaser.yaml` and `.github/workflows/release.yml` that build static `CGO_ENABLED=0` binaries for `darwin` and `linux` (`amd64`, `arm64`), generate SHA-256 checksums, per-archive SBOMs, keyless Sigstore cosign signatures for `checksums.txt`, and a Homebrew Tap formula, and stage compiled binaries into `@taimux/cli-*` npm packages. The release workflow SHALL pin third-party GitHub Actions to commit SHAs and set `persist-credentials: false` on checkout.

#### Scenario: Staging release binaries into `@taimux/cli-*` packages
- **WHEN** `node scripts/stage-npm.mjs --version 0.2.0 --dist <dist-dir>` is executed against compiled platform binaries
- **THEN** the script updates `version` across `npm/taimux/package.json` and all `npm/cli-*/package.json` files and copies each executable binary into its corresponding platform package directory with `0755` permissions

#### Scenario: Release configuration produces SBOMs and keyless cosign signatures
- **WHEN** `.goreleaser.yaml` is validated and executed in a tagged release workflow
- **THEN** GoReleaser generates an SBOM for each release archive and signs `checksums.txt` with keyless Sigstore cosign, publishing both the signature and certificate bundle alongside `checksums.txt`

#### Scenario: Release workflow pins actions and avoids persisted git credentials
- **WHEN** `.github/workflows/release.yml` is inspected
- **THEN** every third-party `uses:` step references a 40-character commit SHA and `actions/checkout` sets `persist-credentials: false`
