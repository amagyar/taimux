# Design

## Context

See `proposal.md` for the stronger termination requirement. `secure-session-control` provides native server confinement, immutable session IDs, a host registry, and scoped native teardown. Its macOS ownership uses inherited OS sessions; Linux uses PID-namespace membership. The user accepted that native boundary as the default.

Observed implementation constraints:

- `SandboxConfig` has driver, writable-path, network, and image settings, but no independent containment selector.
- `Client.runDirect`, attach, writable control clients, and exec completion assume a host tmux executable, local socket, and host-visible files. The protected socket hard link cannot act as a transport into a VM.
- Watch emergency actions currently use `detach-client -E` to execute a host helper. A tmux client launched inside a Linux container cannot execute the macOS host binary that way.
- The registry and termination paths use host process identities. An engine client's PID is not ownership of the workload running in a container or VM.
- Recorder sampling already consumes the tmux client and should follow its transport without changing recording storage.
- Existing Docker startup checks image prerequisites and then rejects unverified complete-server transport. Local Linux verification uses Podman; no production container transport is enabled.

## Goals / Non-Goals

**Goals:** add an explicit full mode, preserve native defaults and interaction semantics, maintain an immutable runtime boundary for the entire session, and verify daemon-inclusive shutdown on each advertised engine/platform combination.

**Non-Goals:** replacing native development, running macOS-only executables in a Linux image, installing container engines, administering shared VMs, supporting remote runtime clusters, implementing durable jobs, or redesigning recorder persistence. Killing a shared engine VM is outside the session lifecycle contract.

## Decisions

### 1. Select the guarantee independently of the native driver

Add `sandbox.containment: native|full`, defaulting to `native`, with a matching CLI override and optional MCP start argument. Full mode requires `sandbox.enabled: true`. Add an engine selector for full mode (`auto`, `podman`, or `docker`); native startup never probes or requires an engine. Reuse the configured OCI image setting with documented runtime-neutral behavior.

The engine adapter uses the installed CLI through structured argv. Advertise only engine/platform/policy combinations verified by real conformance runs; an executable check or claimed Docker compatibility is insufficient. `auto` can choose only an available verified combination. Missing prerequisites and contradictory settings are errors. This avoids interpreting `driver: auto` as permission to change an existing native workflow.

### 2. Own one container per session

Run the complete foreground tmux server and all session execution inside a dedicated Linux container with its own PID namespace, runtime init/reaping behavior, restricted capabilities, and an explicit policy mount/network plan. Resolve the image to an immutable image identity and verify tmux and the requested shell before publication. Full mode defaults to an image-provided shell; an explicitly requested host-only executable must fail instead of running on the host.

The engine/VM must already be reachable; return setup instructions instead of installing an engine, changing its global settings, or stopping a shared VM. Provision images through documented setup commands rather than an implicit installation workflow. A new environment remains provisional until identity, policy, and management readiness checks pass; clean up failed launches using the captured immutable environment ID.

### 3. Represent transport and runtime ownership explicitly

Extend the host registry with an execution mode, transport discriminator, engine/context identity, immutable container ID, session ownership label, immutable image ID, policy version, and cleanup scope. Native socket/process fields retain their existing meaning for native records. Do not synthesize host socket inodes or host PIDs for a contained workload.

Bind operations to that record once and validate ownership through runtime inspection. Commands address the immutable container ID, never a reusable container name. Keep failed or unconfirmed teardown records for reconciliation. Namespace aggregation dispatches by record type so native and full sessions can coexist. Registry readers must reject unknown transport versions and support existing native records safely.

### 4. Execute management through a backend transport

Introduce a transport interface for structured tmux command execution, control-client lifetime, attachment, and private exec-script/completion storage. The contained implementation uses engine exec streams into its exact container. All contained tmux clients and Unix control sockets live inside that environment; management responses are data and never become host shell commands.

Stateful exec must source its wrapper in the same pane shell, while scripts and completion channels are created inside the environment through the transport. Avoid mounting the host registry or the shared host runtime directory merely to reuse native file paths. Map approved workspace paths explicitly and keep screenshot rendering/output and existing recorder storage on the host. Preserve native transport behavior and the future durable-runtime integration point.

### 5. Keep emergency termination on the host

Interactive attach uses a runtime-backed PTY. Watch attach adds a host-owned terminal proxy that forwards output and permitted terminal input, handles geometry/terminal restoration, and intercepts Ctrl+K before it reaches the contained tmux client. The proxy captures the immutable environment identity and invokes host lifecycle control directly. Ctrl+B/d remains ordinary detach; accidental typing stays blocked by read-only watch attachment.

Do not use an in-container `detach-client -E` command to invoke a host helper. A contained server can only request execution from contained clients, and the host proxy accepts no execution instructions from server output. Keep the ordinary native watch implementation unchanged. Tests must include prefix cancellation, multiple viewers, interactive editing, terminal resizing, and failed emergency teardown.

### 6. Preserve the policy and isolate the control authority

Construct a read-only container filesystem with only explicitly permitted workspace writes and documented private runtime/temp storage. Keep host engine sockets, runtime credentials, the host registry, and unrelated host runtime paths outside mounts and the contained environment. Expose no generic host execution endpoint and accept no arbitrary privileged engine flags.

Mounted workspace sockets must not reintroduce host control access. Filesystem, socket, and network enforcement are capability-gated together: if a requested combination cannot preserve this isolation, reject it before publication. Preserve the requested external-network policy rather than silently broadening or disabling it. Native Seatbelt/Bubblewrap support does not imply that an engine-based equivalent is verified.

### 7. Verify teardown through the runtime boundary

Direct kill, watch emergency kill, namespace kill, failed-start cleanup, and natural session exit use one ownership-aware lifecycle service. Stop/remove only the captured environment and verify its stopped state and absence of owned execution before success. Exercise daemonization that changes OS session, process group, ancestry, and inherited file descriptors. Engine API success or disappearance of the local launcher alone is insufficient evidence.

If runtime inspection is unavailable or contradictory, return an unconfirmed-termination error and retain the record. A repeat request may succeed idempotently only when the captured immutable environment is confirmed stopped or absent under the runtime's documented lifecycle semantics. Never target a replacement by display name or signal unrelated host PIDs. Tests must observe actual process/membership outcomes inside the execution OS and preserve sibling containers and namespaces.

### 8. Describe the guarantee at each entry point

Session JSON and doctor expose execution mode, cleanup scope, and runtime support/reason information. Help and README explain Linux toolchain/image prerequisites, explicit full opt-in, native macOS cleanup limits, and setup/recovery errors. A runtime/platform matrix records exactly which combinations passed. Unsupported engines remain disabled, including the current Docker path until the entire conformance contract succeeds.

## Risks / Trade-offs

- [PTY behavior differs between engines and host OSes] → Add real host terminal tests with resize, detach, emergency failure, and terminal restoration before enabling that combination.
- [Workspace mounts expose a host control socket] → Gate support on actual foreign-socket and host-control denial tests for every supported mount/network configuration.
- [Engine/VM outage obscures workload state] → Retain immutable ownership and return unconfirmed teardown; provide repeatable reconciliation without host PID guesses.
- [Image and host toolchains differ] → Document Linux execution and fail clearly for missing image tools; preserve native execution as the default.
- [Transport refactoring affects native users] → Keep native behavior behind the same interface and run the existing native/race suites alongside full-mode conformance.

## Migration Plan

1. Land `secure-session-control` and its accepted native cleanup contract first.
2. Add opt-in configuration, capability reporting, and backward-compatible registry dispatch without enabling an unverified backend.
3. Implement and test the complete container lifecycle, transport, and host watch proxy behind the capability gate.
4. Enable only combinations with completed native-host conformance, publish their setup instructions, and retain explicit unsupported errors elsewhere.
5. Rollback disables new full sessions; existing full records still require ownership-aware teardown or actionable recovery errors. Never recreate a full session under native execution.
