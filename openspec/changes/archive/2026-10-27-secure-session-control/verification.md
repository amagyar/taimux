# Verification follow-up: current status

The confirmed ordinary orphan reproduction is fixed, and all five warnings have fixes or permanent coverage. **The user explicitly accepted native Seatbelt as the macOS default with cleanup limited to inherited OS sessions. C1 is closed against that approved contract.** Descendants that create a new OS session outside tracked ownership remain an accepted native-mode limitation; universal daemon-inclusive termination is planned separately in `full-session-containment` and is not implemented by this change.

## Verification against the accepted scope

| Dimension | Result |
| --- | --- |
| Completeness | 23/23 tasks complete; all 5 modified/added native requirements mapped to implementation or documentation. |
| Correctness | 23 scenarios reviewed against the existing code, permanent regressions, recorded native test results, and README cleanup disclosure. C1's broader daemon guarantee was explicitly removed from native scope by user decision, not proven by the native implementation. |
| Coherence | Proposal, both delta specs, design, and tasks consistently describe backend-scoped cleanup and reference the separate full-containment capability. Native defaults and runtime implementation are unchanged by this planning update. |

Additional mapping for the revised lifecycle/disclosure requirements: `internal/tmux/lifecycle.go` routes direct/emergency/namespace cleanup; `internal/tmux/process_darwin.go` records and discovers inherited OS sessions; `internal/tmux/process_linux.go` discovers owned PID-namespace members. `TestProtectedTerminationOwnsReparentedChildren` covers ordinary orphan cleanup and preservation of another session. README's protected-session section already identifies the native macOS daemon limit. `ServerSupport` and existing native integration tests retain OS-appropriate driver selection without a container dependency.

No applicable verification dimension was skipped. Under the approved native contract, no critical issues or warnings remain from the reviewed findings. This conclusion does not enable a full-containment backend or claim that the daemonized-child behavior has been eliminated. The new `full-session-containment` change is planning only and has its own pending conformance work.

| Finding | Current evidence |
| --- | --- |
| C1, ordinary reparented children | `TestProtectedTerminationOwnsReparentedChildren` passes on macOS for direct kill, real watch Ctrl+K, and cleanup after the original pane exits; another protected session's generated child remains untouched. Ownership now uses persisted OS session membership rather than only current parent links. |
| C1, daemonized children | A temporary macOS test used fork, `setsid()`, and a generated sleep process. That child survived the session-based cleanup. The exact recorded child identity was killed during fixture cleanup and the temporary test source was removed. The user explicitly accepted this native-mode limitation; complete daemon cleanup is tracked by `full-session-containment`. |
| W1 | `TestWatchEmergencySurvivesPrefixCancellation` passes. Private grouped watch views preserve their default key table; interactive clients retain their original session settings. |
| W2 | `TestOperationsRejectSessionNameReuse` passes separately for Send, Mouse, Capture, and Wait using deterministic command barriers around replacement of the original session. |
| W3 | `TestCLIMixedPolicyNamespace` and `TestMCPMixedPolicyNamespace` pass with two protected workspaces and one unrestricted session, checking list, capture, targeted kill, and namespace cleanup while preserving another generated namespace. |
| W4 | `TestConfinedServerBoundary` now checks network outcomes from both server `run-shell` and `new-window` descendants as well as the initial pane. Both supported macOS networking settings passed. |
| W5 | `TestWatchHelperFailureIsReportedByCLI` passes using a real CLI PTY and deterministic identity mismatch. It checks target-specific failure output, absence of success, failing exit status, and preservation of the original session. |

The macOS complete suite, affected-package race checks, vet, and strict OpenSpec validation passed during this follow-up. The final watch-view ownership guard also passed focused macOS regressions. A Linux run exposed an additional launcher-shutdown race in the new ended-pane regression; Linux ownership now records the PID namespace so cleanup can inspect members after launcher exit. After that fix, all seven rebuilt native Linux test binaries passed, including the new orphan, CLI/MCP, watch, and network regressions. The Node-dependent npm staging test was skipped in the Linux container and ran in the macOS suite. Task 5.1 is complete against the subsequently approved native scope. Recording that scope changed planning artifacts and README wording only, so the existing runtime test results remain applicable; both revised OpenSpec changes passed strict validation.

# Initial verification report (historical)

## Advisory assessment

Formal verification found **1 critical issue and 5 warnings**. Fix the critical issue before archiving. The implementation has paths for all three modified requirements, but the checked task list overstates completion of process-tree termination. No implementation changes or task-checkbox changes were made during verification.

| Dimension | Result |
| --- | --- |
| Completeness | 16/16 tasks marked done; all 3 modified requirements mapped to code. Tasks 1.3 and 3.5 are contradicted by the surviving-child reproduction. |
| Correctness | All 15 spec scenarios reviewed. Three additional behavioral checks failed; three scenario test gaps are listed below. |
| Coherence | Registry, complete-server confinement, fail-closed backend support, and host watch helper follow the design. Descendant ownership and operation-wide identity binding have gaps. File organization and code patterns are consistent with the project. |

No artifact-dependent verification checks were skipped. There are no removed or renamed requirements, and no suggestions beyond the issues below.

## Requirement and scenario mapping

| Modified requirement | Implementation evidence | Assessment |
| --- | --- | --- |
| Isolated tmux server socket | `internal/tmux/registry.go:192`, `internal/tmux/lifecycle.go:18`, `internal/tmux/lifecycle.go:228`, `internal/mcp/server.go:201` | Registry routing and namespace lifecycle implemented; operation-wide binding gap W2. |
| Human watch mode with emergency kill switch | `internal/tmux/watch.go:43`, `internal/tmux/watch.go:234`, `internal/tmux/lifecycle.go:376`, `internal/tmux/process.go:119` | Common keyboard workflow implemented; C1 and W1 invalidate broader termination guarantees. |
| Automatic policy-driven session sandboxing | `internal/sandbox/server.go:30`, `internal/sandbox/server.go:63`, `internal/tmux/lifecycle.go:158` | Complete-server native confinement and explicit rejection of unsupported configurations follow the spec. |

| Spec scenario | Code/test evidence and result |
| --- | --- |
| Starting a session does not affect personal tmux | Explicit namespace/endpoint arguments in `client.go:86`; generated namespace separation exercised by `TestLegacyNamespaceDiscoveryAndKillIsolation`. No personal server was accessed. |
| Mixed policies retain a unified session list | Aggregation code present; missing combined fixture (W3). |
| Killing the namespace respects endpoint isolation | `lifecycle.go:431`; generated namespace isolation and protected termination tests. |
| Legacy sessions are not upgraded by assertion | `lifecycle.go:244`; `TestDoctorReportsLegacyProtection` and legacy discovery tests. |
| Watch mode blocks accidental typing | Read-only attach flags; `TestReadOnlyWatcherAllowsExecSendAndMouseWhileIgnoringWatcherKeys`. |
| Emergency kill from watch mode | `TestEmergencyKillFromLiveWatch` covers a retained child; C1 and W1 expose additional failures. |
| Emergency termination targets the triggering watcher | Immutable helper arguments; two-session `TestEmergencyKillFromLiveWatch`. |
| Interactive editing is unaffected by watchers | `TestInteractiveCtrlKWithWatcher`. |
| Failed termination is not reported as success | Error paths and identity unit checks present; output/exit-status coverage gap W5. |
| Auto sandbox driver selects OS-appropriate backend | `ServerSupport`/`ServerLaunch`; native conformance and driver tests. |
| Sandbox blocks unauthorized filesystem writes outside workspace | `TestConfinedServerBoundary` checks both allowed and denied files. |
| Server-mediated execution cannot bypass filesystem restrictions | `TestConfinedServerBoundary` checks `run-shell` and `new-window` filesystem outcomes. |
| A less restricted server is not an escape route | Explicit foreign socket, namespace, pinned endpoint, and attached-host-client tests. |
| Network denial applies to server-created descendants | Inherited server policy is present; dedicated descendant network assertion missing (W4). |
| Unverified driver cannot silently disable protection | `TestProtectedDriverFailsClosed`, image prerequisite tests, and unsupported Linux-network configuration checks. |

## Critical

### C1. Termination loses ownership of reparented descendants

Evidence: `internal/tmux/process.go:33` discovers only the current parent/child tree; `internal/tmux/lifecycle.go:468` roots protected termination at the server's current PID tree. Once an intermediate shell exits, a background descendant can be reparented outside that tree before termination begins.

A disposable macOS protected session ran a short-lived child shell that started a harmless `sleep 60` process with detached standard streams. After that shell exited, `Kill` returned success and removed the session record while the generated sleep process remained alive. The verification fixture recorded its process birth identity and explicitly terminated it during cleanup. `EmergencyKill` calls the same protected termination path (`internal/tmux/lifecycle.go:425`). The surviving process retains the original sandbox policy.

This leaves the managed-descendant portion of **Human watch mode with emergency kill switch** incomplete and contradicts tasks 1.3/3.5. Recommendation: retain session ownership across reparenting using backend-appropriate process containment or lifecycle supervision, verify every owned process has terminated before reporting success, and add a permanent regression for an already-reparented child.

## Warnings

### W1. Prefix cancellation disables the watch emergency key

Evidence: `internal/tmux/watch.go:115` installs Ctrl+K only in the custom watch table. In a real PTY, Ctrl+B followed by Escape and a wait beyond tmux's Escape timeout left the read-only client in the ordinary `root` table; subsequent Ctrl+K left the session running. The custom C-b binding does not prevent tmux's built-in prefix transition.

Recommendation: preserve the watch client's emergency binding across prefix transitions and cancellation without changing interactive clients' behavior. Add a PTY regression covering Ctrl+B, Escape, and then Ctrl+K. This affects the emergency-kill scenario and design decision 3.

### W2. Multi-step operations can follow a reused display name

Evidence: `internal/tmux/send.go:118` and `internal/tmux/send.go:158` use the unbound client for Wait/Capture, resolving the display name again on later commands through `internal/tmux/registry.go:217`. Send (`internal/tmux/send.go:75`) and Mouse (`internal/tmux/mouse.go:160`) use the same repeated-resolution pattern. Exec binds once at its entry point.

A disposable check started `Wait` on a session, killed that session during the wait delay, and created another session with the same name. Wait returned success against the replacement session. The existing old-bound-client test does not exercise these public unbound entry points.

Recommendation: bind Send, Wait, Capture, and Mouse to one immutable session/endpoint at entry, retain that binding through all steps and polling, and return an identity/lifecycle error if the original session disappears. Add a name-reuse regression for these operations. This diverges from design decision 1 and task 2.2.

### W3. Scenario not covered: Mixed policies retain a unified session list

The aggregation implementation is present at `internal/tmux/lifecycle.go:228`, but tests do not create multiple protected policies plus an unrestricted session together in one namespace and check all results and per-name operations. Existing conformance tests use separate namespaces; MCP tests use unrestricted defaults (`internal/mcp/server_test.go:73`).

Recommendation: add a mixed-policy integration fixture and verify CLI/MCP list, capture, kill, and namespace cleanup route to their intended endpoints.

### W4. Scenario not fully covered: Network denial applies to server-created descendants

`internal/tmux/security_test.go:88` checks network access from the initial pane. Server-launched `run-shell` and `new-window` checks at lines 97 and 128 assert filesystem outcomes, but do not assert network denial from those descendants.

Recommendation: run the existing disposable network check through a server-launched descendant and assert the expected allowed/denied result for each supported backend configuration.

### W5. Scenario not fully covered: Failed termination is not reported as success

The error-handling branches exist in the host helper and attach code (`internal/tmux/watch.go:104`, `internal/tmux/watch.go:279`). Registry tests assert errors for invalid identities (`internal/tmux/registry_test.go:111`), but no PTY/CLI test forces the Ctrl+K helper to fail and checks both the visible failure message and resulting exit status.

Recommendation: force a deterministic helper failure in a disposable watcher, assert that it identifies the target and reports no success, and assert a failing CLI exit status.

## Verification evidence and limits

- `openspec validate secure-session-control --strict`, `go test ./...`, `go vet ./...`, and `git diff --check` passed during formal verification. The ordinary suite reused its valid Go test cache for the unchanged implementation.
- Temporary additional Go checks reproduced C1, W1, and W2. W1 was checked again after allowing the full Escape timeout to elapse. These checks failed against the current implementation; the temporary source file was removed afterward. Their generated sessions and sleep processes were cleaned up.
- Earlier native macOS/Linux and scoped race results, including the user's successful Ghostty retest, remain useful evidence for the covered behavior; they do not establish the missing guarantees above.
- The new edge-case reproductions ran on macOS. Remote CI was not run. Docker remains intentionally unsupported and fail-closed; its deterministic prerequisite tests do not claim live Docker conformance.
- Verification inspected project code and disposable test artifacts without reading system policy/profile files or personal tmux sessions.

**Final assessment: 1 critical issue found. Fix before archiving. Also address 5 warnings; no checks were skipped and no suggestions were recorded.**

# Earlier implementation validation

## Results

- macOS arm64, tmux 3.8: `go test ./...` passed.
- macOS arm64: `go test -race ./internal/tmux ./internal/mcp ./internal/recorder ./internal/sandbox ./cmd/taimux` passed.
- `go vet ./...`, `git diff --check`, and strict OpenSpec validation passed.
- Linux arm64, Debian trixie, tmux 3.5a, Bubblewrap 0.12: all seven compiled package test binaries passed in a disposable local Linux container. The Node-dependent npm staging test was skipped because that container has no Node installation; it ran in the macOS suite.
- Added a CI matrix for macOS and Ubuntu native tests, affected-package race checks, and vet. Remote CI has not been run from this workspace.

## Behavioral coverage

The regressions exercise real PTYs, actual file/process outcomes, and isolated session namespaces:

- Watch Ctrl+K, ordinary detach, interactive Ctrl+K, independent viewers, and legacy binding cleanup.
- Signal-resistant background children, process birth mismatches, reused display names, and protected termination without a responsive server.
- Concurrent session creation, namespace isolation, invalid registries, legacy diagnostics, and no fallback to another endpoint.
- Direct and server-mediated filesystem denial, allowed writes, external network policy, foreign socket rejection, and host registry protection under writable ancestors.
- Socket replacement, pinned host control links, and prevention of unrestricted server creation after a connection-time server death.
- Connectionless Unix sockets and prevention of confined code requesting execution through an attached host client.
- Protected stateful shell execution and recording through isolated endpoints.

Tests clean up their own generated sessions and temporary files. They do not require a personal/default tmux server or scan for unrelated stale sessions.

## Same-terminal attach regression

Manual testing in Ghostty exposed a gap: the foreground server inherited the launching CLI's controlling terminal. After that CLI exited, attaching from the same terminal produced a terminal-read EIO and `[server exited unexpectedly]`, even while the session remained alive. Launching with `setsid` removes that inherited terminal association without changing policy permissions.

`TestProtectedWatchFromLaunchingTerminal` starts a protected session and attaches through the same PTY, verifies keyboard input is processed, and verifies ordinary detach preserves the session. It fails with the original process-group-only launch and passes with the fix. A separate disposable PTY reproduction using `TERM=xterm-ghostty` and simulated Ghostty responses also remained attached after the fix. Afterward, macOS `go test ./...`, `go test -race ./internal/tmux`, and `go vet ./...` passed. The same-terminal regression and existing server-boundary/host-client tests passed in the Linux container with rebuilt binaries.

## Supported boundary

Seatbelt supports both external-network settings while reserving Unix control connections for host clients. Bubblewrap currently requires networking disabled and a kernel supporting the required namespaces and seccomp filters. Docker checks image prerequisites but rejects unverified complete-server transport; custom, empty, and `none` drivers cannot enable protection. Socket hard-link failure also fails startup closed.

## Separate test limitation

An additional `go test -race ./...` run failed renderer timing and italic-glyph assertions (`TestRasterizeSpeedUnder50ms` and `TestFourStageFontPipelineAndGlyphCache`). Renderer implementation was not changed in this change. The ordinary complete suite and race checks for all affected packages pass; the full-suite race result must not be described as passing.
