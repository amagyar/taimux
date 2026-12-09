# session-containment Specification

## Purpose

Provides an explicitly selected execution boundary whose lifecycle owns the complete agent workload, including daemonized descendants, while preserving the native local-development workflow as the default.

## Requirements

### Requirement: Explicit containment selection
The system SHALL support explicit native and full containment selection for new sessions through configuration, CLI, and MCP. Native SHALL remain the default. A full request SHALL require sandboxing and SHALL NOT fall back to native or unrestricted execution.

#### Scenario: Existing local workflow remains native
- **WHEN** a user starts a session without selecting full containment
- **THEN** existing native driver selection and sandbox settings apply without requiring a container runtime or VM

#### Scenario: CLI and MCP select the same guarantee
- **WHEN** full containment is selected through configuration, a CLI override, or an MCP start argument
- **THEN** the session is created with the full execution boundary and reports full containment regardless of the entry point

#### Scenario: Contradictory execution settings fail
- **WHEN** a request selects full containment while explicitly disabling sandboxing
- **THEN** startup returns a configuration error and creates no session

### Requirement: Verified backend availability
The system SHALL enable full containment only for a documented runtime/platform/policy combination that passes its conformance suite. It SHALL check runtime reachability, image tools, and the requested enforcement and control capabilities before publishing a session. Failed checks SHALL return an actionable error without creating a native replacement.

#### Scenario: Required engine or VM is unavailable
- **WHEN** a full request cannot reach its selected engine or the engine's required VM
- **THEN** startup reports the unavailable dependency, creates no replacement session, and does not install an engine or alter global runtime settings

#### Scenario: Image or requested configuration is unsupported
- **WHEN** the image lacks tmux or the requested shell, or the backend cannot enforce the requested filesystem/network policy
- **THEN** startup identifies the missing capability and publishes no runnable session

#### Scenario: Installation does not imply verification
- **WHEN** an engine executable exists but its runtime/platform combination has not passed conformance (for example, Docker on macOS prior to local conformance verification)
- **THEN** doctor identifies the full capability as unsupported and full startup fails explicitly

#### Scenario: Verified Linux container backends are enabled
- **WHEN** full containment is requested on Linux with `podman` or `docker` (with `allow_network` set to `false` or `true`) and the selected engine and sandbox image pass preflight checks
- **THEN** the capability gate accepts the combination and creates a full-containment session

### Requirement: Immutable contained session ownership
Each full session SHALL own a dedicated execution environment with an immutable identity bound to its logical namespace, session ID, and policy. All management operations SHALL retain that ownership throughout the operation. Workload-visible names, host PID reuse, and replacement environments SHALL NOT redirect management to another workload.

#### Scenario: Replacement runtime cannot receive an old operation
- **WHEN** a session's environment disappears and another environment reuses its display name
- **THEN** an in-flight operation on the old identity fails rather than reaching the replacement

#### Scenario: Namespace cleanup respects runtime ownership
- **WHEN** a namespace contains native and full sessions and `kill --all` is invoked
- **THEN** its owned sessions are terminated within their declared scopes while other namespaces and unrelated runtime environments remain untouched

### Requirement: Complete workload policy enforcement
The system SHALL apply the configured filesystem and network policy to the contained tmux server, panes, management clients, and workload descendants. Contained code SHALL NOT obtain host execution or runtime administration through control sockets, shared files, credentials, or management output. On Linux, pre-existing Unix sockets under mounted host paths SHALL be masked read-only at launch. Unsupported policy combinations SHALL fail startup rather than broaden authority.

#### Scenario: Server-created process obeys policy
- **WHEN** a contained tmux server launches a command through `run-shell` or `new-window`
- **THEN** allowed workspace operations succeed while denied filesystem writes and network connections remain denied

#### Scenario: Workspace socket cannot grant host control
- **WHEN** a workspace contains a pathname socket leading to an unrelated host service or runtime controller
- **THEN** contained code cannot use it to execute on the host or administer another environment

#### Scenario: Linux pre-existing workspace socket is masked at launch
- **WHEN** a full-containment session starts on Linux (`podman` or `docker`) with a mounted workspace or writable directory containing a pre-existing Unix domain socket
- **THEN** the runtime masks that socket path read-only inside the container so startup succeeds and connection attempts from inside the container fail without reaching the host listener

#### Scenario: Contained server cannot execute through a host watcher
- **WHEN** contained code requests a client-side command through tmux or emits management output resembling a host command
- **THEN** execution remains inside the owned boundary and the host treats received data as data

### Requirement: Contained terminal operations
Full sessions SHALL preserve the existing CLI/MCP session interaction contract: fixed geometry, stateful exec, send, mouse, wait, capture, and recorder transport. Interactive and read-only watch attachment SHALL remain available across the runtime/VM boundary. Watch input SHALL remain read-only, and Ctrl+K SHALL invoke host-owned lifecycle control for the captured immutable environment.

#### Scenario: Stateful interaction works through the runtime transport
- **WHEN** an agent executes a state-changing shell command and subsequently sends input or captures output
- **THEN** the operations address the same contained shell and retain the configured geometry and expected state

#### Scenario: Host watcher stops a daemonized workload
- **WHEN** a read-only watcher presses Ctrl+K while a contained descendant has forked, created a new OS session, and reparented
- **THEN** host lifecycle control tears down the captured environment and verifies termination independently of contained client-side helper execution

#### Scenario: Ordinary detach preserves workload
- **WHEN** a watcher uses Ctrl+B followed by d
- **THEN** only that viewer detaches and the contained session continues running

#### Scenario: Recording transport follows environment lifetime
- **WHEN** recording samples a full session and that environment terminates
- **THEN** samples come from its bound endpoint and the sampler reports session exit without following a replacement environment

### Requirement: Verified daemon-inclusive termination
Direct kill, watch Ctrl+K, and namespace kill SHALL stop the full session's owned execution environment, including daemonized and reparented workload descendants and contained management clients. Success SHALL require confirmation that the owned workload is stopped. Unknown or failed teardown SHALL retain ownership metadata and report failure; disappearance of a local launcher alone SHALL NOT prove success.

#### Scenario: Daemon remains owned after session changes
- **WHEN** a contained workload double-forks, calls `setsid()`, closes inherited streams, and outlives its original pane
- **THEN** termination of its execution environment stops that workload and verification observes no remaining owned execution

#### Scenario: Responsive tmux is unnecessary for emergency teardown
- **WHEN** the contained tmux server is stopped or unresponsive but the runtime remains reachable
- **THEN** host lifecycle control can terminate and verify the entire environment without first obtaining tmux output

#### Scenario: Runtime outage leaves teardown unconfirmed
- **WHEN** the runtime becomes unreachable during termination
- **THEN** the operation returns an unconfirmed-termination error, retains the captured identity for reconciliation, and reports no success

#### Scenario: Repeating confirmed teardown is idempotent
- **WHEN** termination is requested again for an immutable environment already confirmed stopped
- **THEN** it succeeds without signalling an unrelated host process or touching a replacement environment

### Requirement: Accurate containment reporting
Session metadata, doctor, help, and documentation SHALL distinguish native execution and its backend-specific cleanup scope from verified full containment. Native macOS sessions SHALL NOT be described as guaranteeing daemon-inclusive termination. Reported full support SHALL identify the verified runtime/platform configuration and relevant restrictions, including the Linux shared-kernel caveat that workspace socket masking applies to sockets present at launch.

#### Scenario: Mixed modes expose different guarantees
- **WHEN** native Seatbelt and full sessions appear in the same logical namespace
- **THEN** CLI/MCP listing and doctor identify their respective execution modes and cleanup scopes without labelling native scoped cleanup as full containment

#### Scenario: Unsupported full configuration is explained
- **WHEN** full containment is requested with a configuration outside the supported capability matrix
- **THEN** diagnostics identify the unsupported combination and the documented setup requirements instead of silently selecting a weaker mode

#### Scenario: Documentation reflects verified Linux backends and caveats
- **WHEN** a user consults the containment support matrix and threat model
- **THEN** macOS `podman`, Linux `podman`, and Linux `docker` are listed as verified and enabled, macOS `docker` remains listed as disabled/unverified, and the Linux shared-kernel post-launch workspace socket caveat is documented
