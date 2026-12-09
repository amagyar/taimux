# package-distribution Specification

## Purpose

Provides CLI version and build metadata reporting, GoReleaser multi-platform binary and Homebrew Tap formula generation, and zero-`postinstall` `npm` distribution using `@taimux/cli-*` platform-specific `optionalDependencies`.

## Requirements

### Requirement: CLI and MCP version metadata reporting
The system SHALL support `taimux --version` and `taimux version` (in plain text and `--format json`) outputting the semantic version, git commit hash, build date, Go runtime version, and target OS/architecture, and SHALL report the same version in `taimux mcp` `initialize` responses.

#### Scenario: Querying version metadata as JSON
- **WHEN** a user runs `taimux version --format json`
- **THEN** the system outputs a JSON object containing `version`, `commit`, `date`, `go_version`, `os`, and `arch`

### Requirement: Zero-postinstall npm wrapper with `@taimux` platform sub-packages
The system SHALL provide an `npm/` distribution layout where the root `taimux` package declares `@taimux/cli-darwin-arm64`, `@taimux/cli-darwin-x64`, `@taimux/cli-linux-x64`, and `@taimux/cli-linux-arm64` in `optionalDependencies` without any `preinstall`/`install`/`postinstall` scripts, and resolves the platform binary at runtime in `bin/taimux.js` to forward CLI arguments and stdio streams.

#### Scenario: Launcher resolves platform sub-package binary and forwards stdio
- **WHEN** a user or MCP harness invokes `node npm/taimux/bin/taimux.js doctor --format json` with the matching `@taimux/cli-<os>-<arch>` package present
- **THEN** the launcher locates the platform binary via Node module resolution, spawns it with inherited `stdin`/`stdout`/`stderr`, and exits with the binary's exact exit code

#### Scenario: Package manifests contain zero install lifecycle scripts
- **WHEN** the `npm/taimux/package.json` and `npm/cli-*/package.json` manifests are inspected
- **THEN** none of the manifests define `preinstall`, `install`, or `postinstall` scripts, and each `@taimux/cli-*` manifest restricts installation via `"os"` and `"cpu"` fields

### Requirement: GoReleaser and Homebrew Tap release configuration
The system SHALL provide `.goreleaser.yaml` and `.github/workflows/release.yml` that build static `CGO_ENABLED=0` binaries for `darwin` and `linux` (`amd64`, `arm64`), generate SHA-256 checksums, per-archive SBOMs, keyless cosign signatures, SLSA build provenance attestations, and a Homebrew Tap formula, and stage `@taimux/cli-*` npm packages. The workflow SHALL SHA-pin actions, declare read-only top-level permissions with job-scoped write permissions, and set `persist-credentials: false`.

#### Scenario: Staging release binaries into `@taimux/cli-*` packages
- **WHEN** `node scripts/stage-npm.mjs --version 0.2.0 --dist <dist-dir>` is executed against compiled platform binaries
- **THEN** the script updates `version` across `npm/taimux/package.json` and all `npm/cli-*/package.json` files and copies each executable binary into its corresponding platform package directory with `0755` permissions

#### Scenario: Release configuration produces SBOMs and keyless cosign signatures
- **WHEN** `.goreleaser.yaml` is validated and executed in a tagged release workflow
- **THEN** GoReleaser generates an SBOM for each release archive and signs `checksums.txt` with keyless Sigstore cosign, publishing both the signature and certificate bundle alongside `checksums.txt`

#### Scenario: Release workflow generates build provenance attestations
- **WHEN** `.github/workflows/release.yml` runs for a tagged release
- **THEN** the release job runs a SHA-pinned `actions/attest-build-provenance` step to attest release archives and `checksums.txt`

#### Scenario: Release workflow pins actions and avoids persisted git credentials
- **WHEN** `.github/workflows/release.yml` is inspected
- **THEN** every third-party `uses:` step references a 40-character commit SHA, top-level `permissions` is read-only (`contents: read`), write permissions (`contents: write`, `id-token: write`, `attestations: write`) are declared only on the release job, and `actions/checkout` sets `persist-credentials: false`

### Requirement: Apache-2.0 open-source licensing and governance documentation
The repository SHALL publish the canonical OSI Apache License 2.0 text in `LICENSE` at its root and declare `Apache-2.0` consistently across `.goreleaser.yaml` and all `npm/*/package.json` manifests. The repository SHALL include `SECURITY.md` (vulnerability reporting and threat-model reference), `CONTRIBUTING.md`, and `CODE_OF_CONDUCT.md`.

#### Scenario: License metadata is consistent across distribution manifests
- **WHEN** `LICENSE`, `.goreleaser.yaml`, `npm/taimux/package.json`, and `npm/cli-*/package.json` are inspected
- **THEN** `LICENSE` contains the canonical OSI Apache License 2.0 text and every distribution manifest declares `Apache-2.0`

#### Scenario: Security and governance documents are present at repository root
- **WHEN** the repository root is inspected for OpenSSF Best Practices and Scorecard compliance
- **THEN** `SECURITY.md`, `CONTRIBUTING.md`, and `CODE_OF_CONDUCT.md` exist and `SECURITY.md` documents private vulnerability reporting and references `docs/THREAT_MODEL.md`

### Requirement: CI Scorecard, StepSecurity egress auditing, and dependency update automation
All `.github/workflows/*.yml` workflows SHALL SHA-pin third-party `uses:` actions, declare read-only top-level `permissions:` (scoping write permissions to individual jobs), and run `step-security/harden-runner` with `egress-policy: block` and explicit `allowed-endpoints` on Linux jobs. Browser replay tests SHALL run offline. The repository SHALL include `.github/workflows/scorecard.yml` (publishing SARIF) and `.github/dependabot.yml` (`gomod` and `github-actions`).

#### Scenario: All workflows pin actions and enable StepSecurity harden-runner
- **WHEN** all `.github/workflows/*.yml` files are inspected
- **THEN** every third-party `uses:` step references a 40-character commit SHA, every workflow declares read-only top-level `permissions`, and Linux jobs invoke `step-security/harden-runner` with `egress-policy: block` and non-empty `allowed-endpoints`

#### Scenario: Headless browser replay tests stay offline
- **WHEN** the replay verification test launches headless Chrome or Chromium
- **THEN** it passes offline flags disabling background networking, component updates, and first-run network calls so no dynamic CDN endpoints need to be allowlisted

#### Scenario: Scorecard and Dependabot automation are configured
- **WHEN** `.github/workflows/scorecard.yml` and `.github/dependabot.yml` are inspected
- **THEN** `scorecard.yml` runs `ossf/scorecard-action` with `publish_results: true` and SARIF upload, and `dependabot.yml` schedules updates for both `gomod` and `github-actions`

### Requirement: Automated SAST and native Go fuzzing in CI
The repository SHALL include a SHA-pinned CodeQL SAST workflow (`.github/workflows/codeql.yml`) analyzing Go code and uploading SARIF results, and SHALL provide native Go fuzz targets (`func Fuzz*(f *testing.F)`) covering untrusted input parsers.

#### Scenario: CodeQL SAST workflow analyzes Go code with hardened runner
- **WHEN** `.github/workflows/codeql.yml` is inspected
- **THEN** it uses 40-character SHA-pinned actions, declares read-only top-level permissions with `security-events: write` scoped to the analysis job, runs `step-security/harden-runner` in `block` mode, and runs CodeQL analysis for `go`

#### Scenario: Native Go fuzz targets execute cleanly in unit test mode
- **WHEN** `go test ./...` runs on the repository
- **THEN** all `func Fuzz*(f *testing.F)` seed corpora execute and pass without panics or errors
