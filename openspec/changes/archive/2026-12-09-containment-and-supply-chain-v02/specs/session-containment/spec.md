# Spec Delta

## MODIFIED Requirements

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
