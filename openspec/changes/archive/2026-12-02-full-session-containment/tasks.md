# Tasks

## 1. Selection and ownership contracts

- [x] 1.1 Add native/full configuration selection, CLI overrides, and MCP start arguments with native defaults; verify precedence, unchanged native startup without an engine, and rejection of full mode with sandboxing disabled.
- [x] 1.2 Add versioned runtime ownership/transport records and backend dispatch; verify existing native records remain readable, unknown transports fail explicitly, and operations cannot follow a replacement container name or changed engine context.
- [x] 1.3 Expose execution mode, cleanup scope, and verified support/reason in session JSON and doctor; add mixed-mode reporting tests and document the native/full distinction and opt-in configuration in README/help.

## 2. Verified container startup and policy

- [x] 2.1 Implement the structured-argv engine adapter and capability gate; verify missing/unreachable engines, unavailable VMs, unverified combinations, command argument isolation, and absence of native fallback using deterministic fixtures.
- [x] 2.2 Add a documented Linux image recipe and prerequisite probe with immutable image resolution; verify tmux, default image shell, requested command availability, missing images/tools, and clear rejection of host-only executable paths.
- [x] 2.3 Launch the complete foreground tmux server in a provisional dedicated container and publish ownership only after readiness; verify server/descendant membership and cleanup of failed launches by immutable runtime ID.
- [x] 2.4 Enforce configured writable mounts, read-only filesystem, private runtime storage, external-network policy, and host-control isolation; add actual allowed/denied file/network/socket tests and document supported policy combinations before enabling them.

## 3. Backend terminal transport

- [x] 3.1 Introduce backend tmux command/control-client interfaces with the current native implementation; run the existing native command and race regressions to verify argument routing, immutable targets, and writable client lifetime remain intact.
- [x] 3.2 Implement contained tmux commands and control clients through engine exec streams bound to immutable ownership; verify start/list/send/mouse/wait/capture and geometry lock against a real contained server.
- [x] 3.3 Move contained exec wrapper/completion storage behind the transport; verify stateful shell execution, exit codes, timeout behavior, script visibility, and absence of host registry/runtime mounts without introducing durable job semantics.
- [x] 3.4 Route recorder sampling and capture output through the contained client while keeping existing output storage/rendering behavior; verify samples and exit events follow the exact environment and document workspace/runtime path mapping.

## 4. Interactive and watch attachment

- [x] 4.1 Implement runtime-backed interactive PTY attachment; verify ordinary editing, Ctrl+K input, geometry lock, resize handling, detach, cancellation, and terminal restoration on native macOS/Linux hosts.
- [x] 4.2 Implement the host watch terminal proxy with immutable emergency ownership; verify read-only input, Ctrl+B/Escape followed by Ctrl+K, ordinary Ctrl+B/d detach, independent viewers, and termination without any contained host-helper execution.
- [x] 4.3 Report failed or unconfirmed host emergency teardown accurately; assert target-specific output and failing exit status in real CLI PTYs, test contained client-side execution attempts, and document watch guarantees and recovery behavior.

## 5. Daemon-inclusive teardown and recovery

- [x] 5.1 Unify direct kill, emergency kill, namespace kill, natural exit, and failed-start cleanup around immutable runtime ownership; verify mixed native/full cleanup preserves other namespaces, sibling containers, and unrelated host processes.
- [x] 5.2 Confirm whole-environment termination using runtime state and actual workload membership outcomes; add regressions for double-fork/setsid daemons, detached streams, original pane exit, unresponsive tmux, and disappearance of the local engine launcher.
- [x] 5.3 Preserve records on runtime outages and contradictory ownership evidence; verify no success is reported for unknown teardown and repeated confirmed teardown cannot reach a replacement environment.
- [x] 5.4 Add ownership reconciliation and actionable recovery diagnostics; test engine restart/temporary unavailability and stale records, and document recovery steps that preserve unrelated environments and never downgrade full execution.

## 6. Integrated conformance and release gate

- [x] 6.1 Run the full-mode conformance matrix on actual macOS and Linux hosts with each advertised runtime, including CLI/MCP and real watch PTYs; record actual process/policy outcomes and leave every unverified runtime/platform/policy combination disabled.
- [x] 6.2 Run the complete native regression suite, affected race checks, vet, and strict OpenSpec validation together with full-mode tests; verify the published support matrix, setup commands, metadata, and failure behavior agree with the final implementation.

## Workflow follow-up

- Complete and review `secure-session-control` with its accepted native cleanup scope before enabling this dependent capability.
- Review this proposal before starting implementation; no full-containment backend is enabled by planning artifacts alone.
