# Security Policy

## Supported Versions

Security fixes are provided for the latest minor release of `taimux`.

| Version | Supported |
| :--- | :--- |
| `0.2.x` | Yes |
| `< 0.2.0` | No |

## Reporting a Vulnerability

Please **do not** report security vulnerabilities through public GitHub issues, pull requests, or discussions.

Instead, report vulnerabilities privately using [GitHub Security Advisories](https://github.com/amagyar/taimux/security/advisories/new).

When submitting a report, please include:

- A clear description of the vulnerability and its potential impact.
- Minimal reproduction steps, configuration (`.taimux.yaml` / CLI flags / MCP request), and affected `taimux` version (`taimux version`) and OS/platform.
- Any relevant logs, proof-of-concept payloads, or suggested mitigations.

## Response Expectations

- **Acknowledgement:** We aim to acknowledge receipt of new reports within **72 hours**.
- **Triage & Updates:** We will evaluate severity and scope, and provide status updates as we investigate and develop a fix.
- **Coordinated Disclosure:** We will coordinate with the reporter on fix verification, release timing, and credit (if desired) before publishing an advisory.

## Threat Model & Security Architecture

For details on `taimux`'s actors, trust boundaries, project configuration trust gate, MCP host policy ceiling, owner-verified state storage, and explicit non-goals, see [`docs/THREAT_MODEL.md`](docs/THREAT_MODEL.md).

## Verifying Release Artifacts

Official GitHub Releases publish SHA-256 checksums (`checksums.txt`), per-archive SPDX SBOMs (`*.sbom.spdx.json`), GitHub SLSA build provenance attestations, and a keyless Sigstore cosign signature (`checksums.txt.sig`) and certificate (`checksums.txt.pem`):

```bash
# 1. Verify the keyless Sigstore cosign signature on checksums.txt
cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity-regexp '^https://github\.com/amagyar/taimux/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  checksums.txt

# 2. Verify downloaded release archives and SBOMs against checksums.txt
shasum -a 256 -c checksums.txt --ignore-missing
```
