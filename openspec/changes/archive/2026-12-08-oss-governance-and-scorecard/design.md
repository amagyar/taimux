# Design

## Context

See `proposal.md` for motivation. `taimux` v0.1.0 is now published publicly on GitHub (`amagyar/taimux`), Homebrew (`amagyar/homebrew-tap`), and npm (`taimux` + `@taimux/cli-*`). `.github/workflows/release.yml` and `.github/workflows/security.yml` already pin actions to 40-char SHAs and set `persist-credentials: false`, and `cmd/taimux/release_integrity_test.go` validates `.goreleaser.yaml` and `release.yml`.

## Goals / Non-Goals

**Goals:**
- Standardize open-source licensing on `Apache-2.0` across root `LICENSE`, `.goreleaser.yaml`, and all `npm/*/package.json` manifests.
- Satisfy OpenSSF Scorecard and `bestpractices.dev` repository criteria (`SECURITY.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `scorecard.yml`, `dependabot.yml`, `step-security/harden-runner`).
- Enforce workflow and license invariants automatically via Go tests in `cmd/taimux/release_integrity_test.go`.

**Non-Goals:**
- Changing runtime Go behavior or CLI/MCP APIs.
- Enforcing `egress-policy: block` on `harden-runner` immediately (start with `audit` to observe all required endpoints across Go proxy, GitHub, Sigstore, Homebrew, and npm before tightening).
- Enrolling the repository in `bestpractices.dev` UI (manual one-time web step; README badge placeholder/link can be updated once project ID is assigned).

## Decisions

1. **Apache-2.0 license everywhere**
   - Place canonical Apache-2.0 text in root `LICENSE` and update `.goreleaser.yaml` + all 5 `npm/*/package.json` files from `MIT` to `Apache-2.0`.
   - *Rationale:* Explicit patent grant and consistent SPDX identifier across GitHub, Homebrew, and npm.

2. **StepSecurity `harden-runner` on Linux runners with `egress-policy: audit`**
   - Add SHA-pinned `step-security/harden-runner` as the first step in Linux jobs (`ubuntu-latest` in `security.yml` via `if: runner.os == 'Linux'`, `release` in `release.yml`, and `analysis` in `scorecard.yml`).
   - *Rationale:* `harden-runner` runs on Linux runners (not macOS). Starting in `audit` mode provides full egress visibility and StepSecurity/Scorecard credit without risking broken releases on CDN/Sigstore IP changes.

3. **OpenSSF Scorecard workflow (`.github/workflows/scorecard.yml`)**
   - Trigger on `push` to `main`, `branch_protection_rule`, weekly `schedule`, and `workflow_dispatch`.
   - Top-level `permissions: read-all`, job-level minimal permissions (`security-events: write`, `id-token: write`, `contents: read`), SHA-pinned `actions/checkout`, `step-security/harden-runner`, `ossf/scorecard-action`, `actions/upload-artifact`, and `github/codeql-action/upload-sarif`.

4. **Dependabot (`.github/dependabot.yml`)**
   - Weekly updates for `gomod` (`/`) and `github-actions` (`/`), with PR limits so noise stays low while Scorecard's `Dependency-Update-Tool` check scores 10/10.

## Risks / Trade-offs

- [Risk] `github/codeql-action/upload-sarif` requires GitHub Code Scanning to be enabled on the public repo (enabled by default for public repos on GitHub) → Mitigation: `scorecard.yml` follows the official OpenSSF Scorecard template and works out of the box on public repos.
- [Risk] `security.yml` matrix includes `macos-latest`, where `step-security/harden-runner` is unsupported → Mitigation: guard the `harden-runner` step in `security.yml` with `if: runner.os == 'Linux'`.
