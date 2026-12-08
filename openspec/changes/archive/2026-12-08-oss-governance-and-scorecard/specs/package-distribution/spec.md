# Spec Delta

## ADDED Requirements

### Requirement: Apache-2.0 open-source licensing and governance documentation
The repository SHALL publish an Apache License 2.0 `LICENSE` file at its root and declare `Apache-2.0` consistently across `.goreleaser.yaml` and all `npm/*/package.json` manifests. The repository SHALL include `SECURITY.md` (vulnerability reporting and threat-model reference), `CONTRIBUTING.md`, and `CODE_OF_CONDUCT.md`.

#### Scenario: License metadata is consistent across distribution manifests
- **WHEN** `LICENSE`, `.goreleaser.yaml`, `npm/taimux/package.json`, and `npm/cli-*/package.json` are inspected
- **THEN** `LICENSE` contains the Apache License 2.0 text and every distribution manifest declares `Apache-2.0`

#### Scenario: Security and governance documents are present at repository root
- **WHEN** the repository root is inspected for OpenSSF Best Practices and Scorecard compliance
- **THEN** `SECURITY.md`, `CONTRIBUTING.md`, and `CODE_OF_CONDUCT.md` exist and `SECURITY.md` documents private vulnerability reporting and references `docs/THREAT_MODEL.md`

### Requirement: CI Scorecard, StepSecurity egress auditing, and dependency update automation
All GitHub Actions workflows under `.github/workflows/` SHALL pin third-party `uses:` actions to 40-character commit SHAs, declare minimal `permissions:`, and run `step-security/harden-runner` in at least `audit` egress mode on Linux runners. The repository SHALL include a Scorecard workflow (`.github/workflows/scorecard.yml`) publishing SARIF results and a `.github/dependabot.yml` covering `gomod` and `github-actions`.

#### Scenario: All workflows pin actions and enable StepSecurity harden-runner
- **WHEN** all `.github/workflows/*.yml` files are inspected
- **THEN** every third-party `uses:` step references a 40-character commit SHA, every workflow declares explicit minimal `permissions`, and Linux jobs invoke `step-security/harden-runner`

#### Scenario: Scorecard and Dependabot automation are configured
- **WHEN** `.github/workflows/scorecard.yml` and `.github/dependabot.yml` are inspected
- **THEN** `scorecard.yml` runs `ossf/scorecard-action` with `publish_results: true` and SARIF upload, and `dependabot.yml` schedules updates for both `gomod` and `github-actions`
