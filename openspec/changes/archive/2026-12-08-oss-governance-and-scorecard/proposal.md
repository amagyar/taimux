# Proposal

## Why

Now that `taimux` v0.1.0 is published publicly on GitHub, Homebrew, and npm, the repository needs standard open-source governance, licensing, and supply-chain assurance signals (Apache-2.0 license, `SECURITY.md`, OpenSSF Best Practices, OpenSSF Scorecard, StepSecurity `harden-runner`, and Dependabot). Currently there is no root `LICENSE` or `SECURITY.md`, package metadata still declares `MIT`, and CI workflows lack Scorecard reporting, egress auditing, and automated dependency updates.

## What Changes

- **Apache-2.0 License Alignment:**
  - Add root `LICENSE` with the full Apache License 2.0 text.
  - Update license metadata from `MIT` to `Apache-2.0` across `.goreleaser.yaml` and all five `npm/*/package.json` manifests.
- **Open-Source Governance & Security Documentation (for `bestpractices.dev` and Scorecard):**
  - Add `SECURITY.md` documenting supported versions, private vulnerability reporting, response expectations, release signature verification, and linking to `docs/THREAT_MODEL.md`.
  - Add `CONTRIBUTING.md` and `CODE_OF_CONDUCT.md` (Contributor Covenant).
  - Add License, OpenSSF Scorecard, and OpenSSF Best Practices badges to `README.md`.
- **CI Supply-Chain Hardening (Scorecard, StepSecurity, Dependabot):**
  - Add `.github/workflows/scorecard.yml` running SHA-pinned `ossf/scorecard-action` and uploading SARIF results to GitHub Code Scanning.
  - Add SHA-pinned `step-security/harden-runner` (`egress-policy: audit`) to `security.yml`, `release.yml`, and `scorecard.yml`, with explicit minimal `permissions:` blocks.
  - Add `.github/dependabot.yml` for weekly `gomod` and `github-actions` updates.
- **Automated Verification Tests:**
  - Extend `cmd/taimux/release_integrity_test.go` to verify Apache-2.0 consistency across `LICENSE`, `.goreleaser.yaml`, and `npm/*/package.json`, plus SHA-pinned actions and `step-security/harden-runner` across all `.github/workflows/*.yml` files.

## Capabilities

### New Capabilities

### Modified Capabilities
- `package-distribution`: Add open-source licensing (`Apache-2.0`), governance/security documentation (`LICENSE`, `SECURITY.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`), and CI supply-chain posture (`scorecard.yml`, `step-security/harden-runner`, `dependabot.yml`) requirements.

## Impact

- Root docs: `LICENSE`, `SECURITY.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `README.md`
- Distribution metadata: `.goreleaser.yaml`, `npm/taimux/package.json`, `npm/cli-*/package.json`
- CI & automation: `.github/workflows/scorecard.yml`, `.github/workflows/security.yml`, `.github/workflows/release.yml`, `.github/dependabot.yml`
- Tests: `cmd/taimux/release_integrity_test.go`
