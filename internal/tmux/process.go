package tmux

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type processIdentity struct {
	PID   int    `json:"pid"`
	Start string `json:"start"`
}

// A kernel session survives parent exit and job-control process-group changes.
// The leader's birth identity guards against a reused leader PID.
type processSession struct {
	Leader processIdentity `json:"leader"`
	ID     int             `json:"id"`
}

func identifyProcess(pid int) (processIdentity, error) {
	start, err := processStart(pid)
	if err != nil {
		return processIdentity{}, err
	}
	return processIdentity{PID: pid, Start: start}, nil
}
func (p processIdentity) matches() bool {
	if p.PID <= 1 || p.Start == "" {
		return false
	}
	start, err := processStart(p.PID)
	return err == nil && start == p.Start
}

func descendants(ctx context.Context, roots []int) ([]processIdentity, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return nil, err
	}
	children := map[int][]int{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		children[ppid] = append(children[ppid], pid)
	}
	seen := map[int]bool{}
	var result []processIdentity
	var walk func(int)
	walk = func(pid int) {
		if pid <= 1 || seen[pid] {
			return
		}
		seen[pid] = true
		for _, child := range children[pid] {
			walk(child)
		}
		if id, err := identifyProcess(pid); err == nil {
			result = append(result, id)
		}
	}
	for _, pid := range roots {
		walk(pid)
	}
	return result, nil
}
func terminateProcesses(ctx context.Context, ids []processIdentity) error {
	// Children first, so their parents can reap them before the parent exits.
	for _, id := range ids {
		if id.matches() {
			if err := unix.Kill(id.PID, unix.SIGTERM); err != nil && err != unix.ESRCH {
				return err
			}
		}
	}
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		alive := false
		for _, id := range ids {
			alive = alive || id.matches()
		}
		if !alive {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, id := range ids {
		if id.matches() {
			if err := unix.Kill(id.PID, unix.SIGKILL); err != nil && err != unix.ESRCH {
				return err
			}
		}
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		alive := false
		for _, id := range ids {
			alive = alive || id.matches()
		}
		if !alive {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return fmt.Errorf("managed processes did not terminate")
}

// freezeDescendants closes the fork/reparent race before teardown. Only
// identities observed as descendants of the requested roots are signalled.
func freezeDescendants(ctx context.Context, roots []int) ([]processIdentity, error) {
	return freezeProcessSet(ctx, func() ([]processIdentity, error) { return descendants(ctx, roots) })
}

func freezeProtected(ctx context.Context, rec sessionRecord) ([]processIdentity, error) {
	return freezeProcessSet(ctx, func() ([]processIdentity, error) { return protectedProcesses(ctx, rec) })
}

func freezeProcessSet(ctx context.Context, discover func() ([]processIdentity, error)) ([]processIdentity, error) {
	stopped := map[processIdentity]bool{}
	var latest []processIdentity
	for pass := 0; pass < 16; pass++ {
		ids, err := discover()
		if err != nil {
			resumeProcesses(latest)
			return nil, err
		}
		added := false
		// Stop ancestors first, then discover any children forked before that stop.
		for i := len(ids) - 1; i >= 0; i-- {
			id := ids[i]
			if stopped[id] || !id.matches() {
				continue
			}
			if err := unix.Kill(id.PID, unix.SIGSTOP); err != nil && err != unix.ESRCH {
				resumeProcesses(append(latest, ids...))
				return nil, err
			}
			stopped[id] = true
			added = true
		}
		for _, id := range ids {
			found := false
			for _, previous := range latest {
				if previous == id {
					found = true
					break
				}
			}
			if !found {
				latest = append(latest, id)
			}
		}
		if !added {
			return latest, nil
		}
	}
	resumeProcesses(latest)
	return nil, fmt.Errorf("process tree did not stabilize for termination")
}
func resumeProcesses(ids []processIdentity) {
	for _, id := range ids {
		if id.matches() {
			_ = unix.Kill(id.PID, unix.SIGCONT)
		}
	}
}
