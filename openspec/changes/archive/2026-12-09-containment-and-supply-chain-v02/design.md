# Design

## Context

See `proposal.md` for motivation and scope.

Current codebase state:
- `internal/sandbox/engine.go` gates full containment via `DefaultCapabilityMatrix`, currently enabling only `podman/darwin` (`AllowNetwork: false` and `true`).
- `internal/sandbox/container.go` builds `run -d` arguments (`--init`, `--read-only`, `--cap-drop=ALL`, `--security-opt no-new-privileges`, `--pids-limit 256`, private `/tmp` & `/run/taimux` tmpfs, `--network none` when `AllowNetwork=false`, and explicit `--mount type=bind,...` mounts).
- The 5 live full-containment conformance tests (`internal/sandbox/container_test.go`, `internal/tmux/contained_live_test.go`, `cmd/taimux/containment_test.go`, `internal/mcp/containment_test.go`, `internal/recorder/contained_sampler_test.go`) hardcode `runtime.GOOS != "darwin"` and `EnginePodman`.
- `.github/workflows/security.yml` only runs native sandbox tests (`bwrap` on `ubuntu-latest`, Seatbelt on `macos-latest`).
- `.github/workflows/{security,release,scorecard}.yml` run `step-security/harden-runner` in `audit` mode.
- The first live OpenSSF Scorecard run on `main` scored `5.7/10`, with code-fixable gaps in `Token-Permissions` (0), `SAST` (0), `Fuzzing` (0), `Signed-Releases` (8), and `License` (9).

## Goals / Non-Goals

**Goals:**
- Verify and enable `podman/linux` and `docker/linux` (both `AllowNetwork: false` and `true`) in `DefaultCapabilityMatrix`, backed by automated live conformance runs on GitHub Actions `ubuntu-latest`.
- Prevent Linux shared-kernel containers from connecting to pre-existing host Unix domain sockets inside mounted workspace/writable paths without requiring host root privileges or custom kernel LSM profiles.
- Parameterize the 5 live containment conformance tests so they run cleanly across `(engine, os)` combinations both locally and in CI.
- Harden all Linux GitHub Actions jobs with `step-security/harden-runner` in `egress-policy: block` mode using minimal, explicit `allowed-endpoints`.
- Eliminate headless Chrome background network traffic in `internal/recorder/replay_test.go`.
- Resolve all code-actionable OpenSSF Scorecard findings (`Token-Permissions`, `SAST`, `Fuzzing`, `Signed-Releases`, `License`) and enforce them in `cmd/taimux/release_integrity_test.go`.

**Non-Goals:**
- Enabling `docker/darwin` in `DefaultCapabilityMatrix` before a real local macOS Docker conformance run passes.
- Installing or modifying host-wide AppArmor/SELinux profiles or container runtime daemon settings on Linux (prohibited by `session-containment`).
- Guaranteeing runtime interception of *new* host-user Unix sockets created inside `/workspace` *after* container launch on shared-kernel Linux hosts (documented as a known boundary in `docs/THREAT_MODEL.md`).
- Configuring external GitHub repository settings (branch protection rulesets, org contributors) via code.

## Decisions

### 1. Linux pre-launch workspace socket masking (bind-mount `/dev/null` RO)
- **Decision:** On `runtime.GOOS == "linux"`, `BuildContainerMounts` (or a dedicated helper called by `BuildContainerLaunchArgs`) walks each mounted host directory (skipping symlinks and bounding traversal against giant vendor/VCS trees such as `.git` or deeply nested unreadable dirs) to discover existing `fs.ModeSocket` entries, and appends a read-only bind mount `--mount type=bind,src=/dev/null,dst=<guestSocketPath>,ro` for each socket found.
- **Rationale:** On macOS, VirtioFS / the VM boundary blocks connections to host pathname Unix sockets automatically. On Linux, containers share the host kernel, and `--network none` isolates only *abstract* Unix sockets, not filesystem pathname sockets. In rootless Podman, container UID `0` maps to the host user's UID, so file permissions do not block host-user sockets either. Masking existing sockets with read-only `/dev/null` bind mounts works on stock Ubuntu/Debian/Fedora without root, keeps workspace startup functional, and directly satisfies the `Workspace socket cannot grant host control` scenario.
- **Alternatives considered:**
  - *Fail closed on any socket in workspace:* Simpler, but breaks legitimate workspaces that happen to contain a stray socket file and fails the conformance scenario where startup succeeds and `connect()` is denied.
  - *Require SELinux enforcing or custom AppArmor profile:* Stronger post-launch guarantee, but fails out-of-the-box on Ubuntu/`ubuntu-latest` and requires root setup.
  - *Seccomp blocking `AF_UNIX`:* Breaks `tmux` inside the container, which requires `AF_UNIX` for `/run/taimux/tmux.sock`.

### 2. Parameterized live conformance tests & CI matrix on `ubuntu-latest`
- **Decision:** Replace the hardcoded `runtime.GOOS != "darwin"` and `EnginePodman` checks in the 5 live conformance tests with a shared test helper driven by `TAIMUX_CONFORMANCE_ENGINE` (defaulting to `podman` on `darwin`, or iterating verified/selected engines on `linux` when `TAIMUX_CONFORMANCE_ENGINE` is set to `docker` or `podman`) and `TAIMUX_CONFORMANCE_IMAGE` (defaulting to `localhost/taimux-sandbox:latest`). Add a `linux-containment` matrix job (`engine: [docker, podman]`) to `.github/workflows/security.yml` on `ubuntu-latest` that builds `containers/Containerfile` and runs the 5 live conformance tests.
- **Rationale:** `ubuntu-latest` includes Docker out-of-the-box and installs Podman cleanly via `apt-get`, giving repeatable, zero-extra-hardware live verification on every PR and push to `main`. `docker/darwin` remains `Verified: false` until verified locally on a macOS host with Docker.
- **Alternatives considered:**
  - *One-off manual verification on a personal Linux VM:* Leaves Linux containment unguarded against future regressions.
  - *Running Docker on `macos-latest` GitHub runners:* Nested virtualization / Docker Desktop is unreliable and unavailable on standard `macos-latest` runners.

### 3. Engine compatibility nuances between Podman and Docker on Linux
- **Decision:** Verify and normalize any CLI/JSON differences between `docker` and `podman` in `internal/sandbox/engine.go`, `image.go`, and `container.go` during conformance:
  - `inspect --format json` returns a JSON array on both `podman` and `docker` (`Id`, `Name`, `Image`, `State`, `Config.Labels`); ensure `docker inspect --format '{{json .}}'` vs `--format json` compatibility (note: older Docker CLI versions accept `--format json` since Docker 23+; `ubuntu-latest` ships Docker 24+/26+, verify during CI run).
  - `docker info --format json` vs `podman info --format json` is already handled in `extractEngineContext`.
  - Rootless Podman on `ubuntu-latest`: verify `--pids-limit 256`, `--tmpfs`, `--init`, and `newuidmap`/`subuid` behavior on `ubuntu-latest` (use `podman` rootless or document any required runner setup in `security.yml`, without altering `taimux` runtime behavior).

### 4. Offline headless Chrome verification in `replay_test.go`
- **Decision:** Pass `--disable-background-networking`, `--disable-component-update`, `--no-first-run`, `--disable-sync`, `--metrics-recording-only`, and `--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE localhost` to `google-chrome` in `verifyReplayInHeadlessChrome` (`internal/recorder/replay_test.go`).
- **Rationale:** Eliminates outbound calls to `clients2.googleusercontent.com` and rotating `*.gvt1.com` CDN hosts observed in StepSecurity audit run `48212636576`, keeping `security.yml` and `release.yml` egress allowlists tight and deterministic.

### 5. StepSecurity `harden-runner` `block` mode & per-workflow allowlists
- **Decision:** Switch `egress-policy: block` on all Linux jobs across `security.yml`, `scorecard.yml`, `codeql.yml`, and `release.yml` with minimal per-job `allowed-endpoints`:
  - `security.yml` (`native` job): GitHub, `apt` Ubuntu repos, Go proxy/toolchain (`proxy.golang.org`, `sum.golang.org`, `storage.googleapis.com` / `go.dev` as needed by `setup-go`).
  - `security.yml` (`linux-containment` job): Above plus container registry endpoints needed to build `containers/Containerfile` (`registry-1.docker.io`, `auth.docker.io`, `production.cloudflare.docker.com`, `deb.debian.org`).
  - `scorecard.yml`: GitHub API, OSSF Scorecard endpoints (`api.securityscorecards.dev`, `api.osv.dev`, `deps.dev`, etc. observed from run `48212636674`).
  - `codeql.yml`: GitHub / CodeQL bundle & Go proxy endpoints.
  - `release.yml`: GitHub, `apt`, Go proxy, Node/npm registry (`registry.npmjs.org`), Sigstore Fulcio/Rekor/TUF (`fulcio.sigstore.dev`, `rekor.sigstore.dev`, `tuf-repo-cdn.sigstore.dev`), GoReleaser/Syft/Cosign download endpoints.
- **Rationale:** Per-job allowlists minimize blast radius (e.g., `native` tests don't need Docker Hub or npm registry access).

### 6. OpenSSF Scorecard code fixes
- **Decision:**
  - `Token-Permissions`: Set top-level `permissions: contents: read` in `.github/workflows/release.yml`, and move `contents: write`, `id-token: write`, and `attestations: write` to `jobs.release.permissions`.
  - `SAST`: Add `.github/workflows/codeql.yml` (SHA-pinned `github/codeql-action/{init,autobuild,analyze}`, `languages: go`, top-level `permissions: contents: read`, job-level `security-events: write`, `harden-runner` in `block` mode).
  - `Fuzzing`: Add native Go fuzz tests (`func Fuzz*(f *testing.F)`) in packages that parse untrusted external input (e.g., `internal/config` YAML/policy parsing and `internal/monitor` or `internal/tmux` ANSI/control-sequence sanitization).
  - `Signed-Releases`: Add SHA-pinned `actions/attest-build-provenance` step in `.github/workflows/release.yml` after GoReleaser runs, attesting `dist/*.tar.gz` and `dist/checksums.txt`.
  - `License`: Replace `LICENSE` with the exact canonical OSI Apache-2.0 text so Scorecard's `License` check recognizes it cleanly (10/10).
  - Update `cmd/taimux/release_integrity_test.go` to enforce top-level read-only permissions, `egress-policy: block` with non-empty `allowed-endpoints`, `codeql.yml`, and `attest-build-provenance`.

## Risks / Trade-offs

- **[Linux workspace socket walk performance on huge repos]** -> Skip symlinks and well-known non-socket VCS/dependency trees (e.g., `.git`) or cap depth/entries cleanly while still scanning workspace roots and subdirs; keep the scan fast and deterministic.
- **[Linux post-launch workspace socket creation]** -> Bind-masking only covers sockets present at container launch; explicitly document this shared-kernel boundary in `docs/THREAT_MODEL.md` and `README.md`.
- **[`harden-runner` `block` mode breaking a job due to a missed CDN/mirror endpoint]** -> Verify `security.yml`, `scorecard.yml`, and `codeql.yml` live on a PR before merging; for `release.yml` (which only runs on `v*` tags), double-check every endpoint against StepSecurity audit run `48207448095` plus the newly added `attest-build-provenance` endpoint (`api.github.com` / Sigstore).
- **[Rootless Podman quirks on `ubuntu-latest`]** -> Test both `docker` and `podman` live in the `linux-containment` CI job before flipping `Verified: true` in `DefaultCapabilityMatrix` (or verify and adjust flags if `podman` on `ubuntu-latest` needs rootless storage/cgroup tweaks in the runner setup).
