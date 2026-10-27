# Tasks

## 1. Restore effective watch termination

- [x] 1.1 Replace the literal session-format shell command with a quoted helper bound to the actual watch client's exact endpoint/session identity; verify a real PTY Ctrl+K terminates the watched session instead of printing `can't find session: #{session_name}`.
- [x] 1.2 Scope emergency keys to watch clients and preserve independent watcher cleanup; verify interactive Ctrl+K reaches its pane and two watched sessions retain independent kill/detach behavior.
- [x] 1.3 Verify helper termination against recorded processes within the backend's cleanup scope and report failures; test a foreground command with a background child, already-ended sessions, failed termination, and PID identity mismatch.
- [x] 1.4 Update watch help/README and replace binding-string-only assertions with portable macOS/Linux PTY helpers; verify the documented watch workflow and ordinary detach on both platforms.

## 2. Introduce immutable identity and endpoint routing

- [x] 2.1 Add a versioned, owner-only namespace registry with immutable session IDs, policy version, endpoint, and process identity; verify atomic concurrent creates, duplicate-name rejection, stale reconciliation, and namespace separation.
- [x] 2.2 Route every tmux operation through exact registered endpoint resolution; verify start/list/attach/exec/send/mouse/capture/kill and custom session options cannot fall back to an unrestricted endpoint on lookup failure.
- [x] 2.3 Aggregate unrestricted and sandboxed sessions for CLI/MCP lifecycle operations; verify namespace `kill --all` leaves another namespace and personal tmux untouched.
- [x] 2.4 Add policy-version diagnostics and legacy-session discovery; verify doctor identifies pane-only protection and documentation explains restart requirements and the logical meaning of `--socket`.

## 3. Confine the server and its control authority

- [x] 3.1 Launch a complete foreground tmux server per sandboxed session under its driver and retain manual geometry/null configuration; verify server-launched `run-shell` and `new-window` writes outside policy fail while allowed writes work.
- [x] 3.2 Enforce Seatbelt local-socket allowlisting and protected registry paths independently of external networking; verify foreign explicit/default tmux sockets cannot grant execution and both `allow_network` settings preserve intended local controls.
- [x] 3.3 Add Bubblewrap private runtime/temp views, isolated process visibility, and protected control mounts; verify writable overlays and explicit foreign socket paths cannot re-expose a less restricted server and external network denial still holds.
- [x] 3.4 Implement complete-server Docker launch capability checks and reject unsupported custom/none/empty enabled drivers without fallback; verify missing tmux/shell, missing driver, and unverified isolation configurations return specific errors before an unrestricted session starts.
- [x] 3.5 Reconnect the watch helper, recorder transport, and lifecycle cleanup to isolated endpoints; verify host management remains usable and killed sessions leave no managed server or background processes within the backend's cleanup scope.
- [x] 3.6 Document backend support, local-socket restrictions, required Docker image tools, and compatibility changes; verify doctor/help match the actual supported configurations.

## 4. Validate the complete security boundary

- [x] 4.1 Add native macOS and Linux integration coverage for direct-write denial, server-mediated denial, foreign-server denial, and endpoint isolation with allowed and denied external networking; verify each backend is enabled only when its conformance suite passes.
- [x] 4.2 Run `go test ./...` and `go vet ./...` plus the real watch/escape scenarios; verify results include actual file/process outcomes and that personal tmux sessions remain unaffected.

## 5. Resolve verification findings

- [x] 5.1 Retain ownership of protected descendants within the documented native cleanup scope after intermediate parents exit; verify direct kill and emergency kill stop ordinary reparented children without signalling another session's processes, and record the user-approved macOS new-OS-session limitation with full daemon cleanup tracked in `full-session-containment`.
- [x] 5.2 Preserve the watch emergency key across prefix cancellation and navigation; verify Ctrl+B, Escape, then Ctrl+K and ordinary interactive editing in real PTYs.
- [x] 5.3 Bind Send, Wait, Capture, and Mouse to immutable session identity for their full operation; verify in-flight operations reject replacement sessions with reused names.
- [x] 5.4 Add mixed-policy namespace integration coverage for CLI/MCP list, capture, kill, and namespace cleanup.
- [x] 5.5 Assert allowed/denied network outcomes from server-launched descendants for supported backend configurations.
- [x] 5.6 Force a watch-helper failure in a PTY and assert its target-specific failure message, absence of success, and failing CLI exit status.
- [x] 5.7 Run the complete suite, affected race checks, vet, and native backend regressions; update the verification report against the final implementation.

## Workflow follow-up

- Native Seatbelt remains the macOS default. C1 is closed against the explicitly accepted inherited-OS-session cleanup contract; this does not claim universal daemon cleanup.
- Implement opt-in verified container/VM execution under `full-session-containment` before advertising the stronger termination guarantee.
