# Design

## Context

See `proposal.md` for motivation (`REVIEW.md` §4). `.github/workflows/release.yml` already requests `id-token: write` for `npm publish --provenance`, so GitHub Actions OIDC identity is already available for keyless Sigstore cosign signing without managing long-lived GPG or signing keys.

## Goals / Non-Goals

**Goals:**
- Emit verifiable per-archive SBOMs (`syft` SPDX JSON) and keyless cosign signature + certificate for `checksums.txt` in `.goreleaser.yaml`.
- Harden `.github/workflows/release.yml` by pinning all `uses:` actions to 40-character commit SHAs and setting `persist-credentials: false` on `actions/checkout`.
- Keep local `goreleaser release --snapshot --clean --skip=sign` / `goreleaser check` runnable without OIDC credentials.

**Non-Goals:**
- Unifying the Go module path / GitHub org (`github.com/adev/taimux` vs `taimux` vs `amagyar`) — handled in the separate repo-hygiene PR before tagging.
- Managing a long-lived GPG signing key.

## Decisions

1. **Keyless Sigstore cosign on `checksums.txt` (`signs:` in `.goreleaser.yaml`)**
   - Configure GoReleaser `signs:` with `cmd: cosign`, `artifacts: checksum`, `signature: "${artifact}.sig"`, `certificate: "${artifact}.pem"`, and `args: ["sign-blob", "--output-certificate=${certificate}", "--output-signature=${signature}", "${artifact}", "--yes"]`.
   - *Rationale:* Signing `checksums.txt` covers all archives and SBOMs transitively with a single OIDC signature and zero secret keys to rotate.

2. **Per-archive SBOMs via `syft` (`sboms:` in `.goreleaser.yaml`)**
   - Configure `sboms: [{ artifacts: archive }]` using GoReleaser's built-in `syft` integration, installing `syft` in `.github/workflows/release.yml` via a SHA-pinned installer action.

3. **Workflow supply-chain hardening**
   - Pin `actions/checkout`, `actions/setup-go`, `actions/setup-node`, `goreleaser/goreleaser-action`, `sigstore/cosign-installer`, and `anchore/sbom-action` (or `syft` installer) to 40-character commit SHAs with `# vX.Y.Z` inline comments.
   - Add `persist-credentials: false` to `actions/checkout`.

## Risks / Trade-offs

- [Risk] `goreleaser` snapshot builds locally without `cosign` or OIDC fail if `signs:` runs unconditionally → Mitigation: document `--skip=sign` for local snapshot builds (GoReleaser already skips `signs:` in `--snapshot` mode by default).
