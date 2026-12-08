# Tasks

## 1. Apache-2.0 Licensing & Governance Docs

- [x] 1.1 Add root `LICENSE` (Apache License 2.0) and update `license` from `MIT` to `Apache-2.0` in `.goreleaser.yaml` and all five `npm/*/package.json` manifests; verify with a Go test in `cmd/taimux/release_integrity_test.go` asserting `LICENSE` and all distribution manifests declare `Apache-2.0`.
- [x] 1.2 Add `SECURITY.md` (supported versions, private vulnerability reporting via GitHub Security Advisories, release verification, and link to `docs/THREAT_MODEL.md`), `CONTRIBUTING.md`, and `CODE_OF_CONDUCT.md`, and add License + OpenSSF Scorecard badges to `README.md`; verify all files exist and `SECURITY.md` references `docs/THREAT_MODEL.md` via Go test in `cmd/taimux/release_integrity_test.go`.

## 2. CI Supply-Chain Hardening (Scorecard, StepSecurity, Dependabot)

- [x] 2.1 Add SHA-pinned `step-security/harden-runner` (`egress-policy: audit`) to Linux jobs in `.github/workflows/security.yml` and `.github/workflows/release.yml`, add `.github/workflows/scorecard.yml` (SHA-pinned `ossf/scorecard-action`, `step-security/harden-runner`, `actions/upload-artifact`, `github/codeql-action/upload-sarif`, `publish_results: true`), and add `.github/dependabot.yml` (`gomod` + `github-actions` weekly); verify with Go tests in `cmd/taimux/release_integrity_test.go` asserting SHA-pinned actions, minimal `permissions`, `harden-runner` on Linux jobs, `scorecard.yml`, and `dependabot.yml`.
