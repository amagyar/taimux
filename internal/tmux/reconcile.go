package tmux

import (
	"context"
	"fmt"
	"strings"

	"github.com/amagyar/taimux/internal/sandbox"
)

// ReconcileIssue describes an ownership discrepancy or unconfirmed teardown
// discovered while reconciling the namespace registry against live runtimes.
type ReconcileIssue struct {
	Session       string `json:"session"`
	SessionID     string `json:"session_id"`
	ExecutionMode string `json:"execution_mode"`
	ContainerID   string `json:"container_id,omitempty"`
	State         string `json:"state"`
	Detail        string `json:"detail"`
	Recovery      string `json:"recovery"`
}

// Reconcile inspects registered sessions against their backing runtimes without
// downgrading full sessions or touching unrelated containers/namespaces.
// When pruneConfirmedAbsent is true, records whose immutable container is confirmed
// absent by a reachable matching engine context are pruned from the registry.
func (c *Client) Reconcile(ctx context.Context, pruneConfirmedAbsent bool) ([]ReconcileIssue, error) {
	unlock, err := c.lockRegistry(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()

	r, err := c.readRegistry()
	if err != nil {
		return nil, err
	}

	var issues []ReconcileIssue
	modified := false

	for name, rec := range r.Sessions {
		if !rec.isContained() {
			if !rec.Server.matches() {
				issues = append(issues, ReconcileIssue{
					Session:       name,
					SessionID:     rec.ID,
					ExecutionMode: "native",
					State:         "stale_native_record",
					Detail:        fmt.Sprintf("host server PID %d is no longer running", rec.Server.PID),
					Recovery:      fmt.Sprintf("re-run `taimux kill %s` or start a new session with name %q", name, name),
				})
				if pruneConfirmedAbsent {
					delete(r.Sessions, name)
					modified = true
				}
			}
			continue
		}

		rt := rec.Runtime
		if rt == nil {
			issues = append(issues, ReconcileIssue{
				Session:       name,
				SessionID:     rec.ID,
				ExecutionMode: "full",
				State:         "corrupt_runtime_metadata",
				Detail:        "missing container runtime metadata",
				Recovery:      "inspect registry and remove corrupt entry manually",
			})
			continue
		}

		inspFn := c.containerInspector
		if inspFn == nil {
			inspFn = defaultInspectContainer
		}
		insp, inspErr := inspFn(ctx, rt)
		if inspErr != nil {
			detail := inspErr.Error()
			if rec.TeardownError != "" {
				detail = fmt.Sprintf("%s (last teardown error: %s)", detail, rec.TeardownError)
			}
			issues = append(issues, ReconcileIssue{
				Session:       name,
				SessionID:     rec.ID,
				ExecutionMode: "full",
				ContainerID:   rt.ContainerID,
				State:         "runtime_unreachable",
				Detail:        detail,
				Recovery:      fmt.Sprintf("restore container runtime %q (e.g. `podman machine start`) and run `taimux kill %s` to confirm termination; never downgrade to native execution", rt.Engine, name),
			})
			continue
		}

		if rt.EngineContext != "" && insp.EngineContext != "" && insp.EngineContext != rt.EngineContext {
			issues = append(issues, ReconcileIssue{
				Session:       name,
				SessionID:     rec.ID,
				ExecutionMode: "full",
				ContainerID:   rt.ContainerID,
				State:         "context_mismatch",
				Detail:        fmt.Sprintf("recorded engine context %q does not match active context %q", rt.EngineContext, insp.EngineContext),
				Recovery:      fmt.Sprintf("switch back to engine context %q before running `taimux kill %s`", rt.EngineContext, name),
			})
			continue
		}

		if !insp.Exists {
			issues = append(issues, ReconcileIssue{
				Session:       name,
				SessionID:     rec.ID,
				ExecutionMode: "full",
				ContainerID:   rt.ContainerID,
				State:         "container_absent",
				Detail:        "owned container is confirmed absent",
				Recovery:      fmt.Sprintf("run `taimux kill %s` to prune the stale registry record", name),
			})
			if pruneConfirmedAbsent {
				delete(r.Sessions, name)
				modified = true
			}
			continue
		}

		if insp.ContainerID != "" && insp.ContainerID != rt.ContainerID ||
			insp.Labels["taimux.session_id"] != rec.ID ||
			insp.Labels["taimux.ownership"] != rt.OwnershipLabel {
			issues = append(issues, ReconcileIssue{
				Session:       name,
				SessionID:     rec.ID,
				ExecutionMode: "full",
				ContainerID:   rt.ContainerID,
				State:         "ownership_contradiction",
				Detail:        fmt.Sprintf("container %s labels/ID contradict recorded ownership", rt.ContainerID),
				Recovery:      fmt.Sprintf("inspect container %s manually with `%s inspect %s`; refusing to signal an unverified container", rt.ContainerID, rt.Engine, rt.ContainerID),
			})
			continue
		}

		if !insp.Running {
			issues = append(issues, ReconcileIssue{
				Session:       name,
				SessionID:     rec.ID,
				ExecutionMode: "full",
				ContainerID:   rt.ContainerID,
				State:         "container_stopped",
				Detail:        fmt.Sprintf("container exited (exit_code=%d)", insp.ExitCode),
				Recovery:      fmt.Sprintf("run `taimux kill %s` to remove the stopped container and clear its record", name),
			})
			if pruneConfirmedAbsent {
				adapter := c.containerAdapter
				if adapter == nil {
					adapter = sandbox.NewEngineAdapter(rt.Engine, "", nil)
				}
				if rmErr := sandbox.ForceRemoveContainer(ctx, adapter, rt.ContainerID); rmErr == nil {
					delete(r.Sessions, name)
					modified = true
				}
			}
			continue
		}

		if strings.TrimSpace(rec.TeardownState) != "" {
			issues = append(issues, ReconcileIssue{
				Session:       name,
				SessionID:     rec.ID,
				ExecutionMode: "full",
				ContainerID:   rt.ContainerID,
				State:         "teardown_" + rec.TeardownState,
				Detail:        rec.TeardownError,
				Recovery:      fmt.Sprintf("container %s is still running after an unconfirmed teardown; re-run `taimux kill %s`", rt.ContainerID, name),
			})
		}
	}

	if modified {
		if err := c.writeRegistry(r); err != nil {
			return issues, err
		}
	}
	return issues, nil
}
