package tmux

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"strconv"
	"strings"
)

func processStart(pid int) (string, error) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return "", err
	}
	if p.Proc.P_pid == 0 || p.Proc.P_stat == 5 {
		return "", unix.ESRCH
	}
	return fmt.Sprintf("%d.%06d", p.Proc.P_starttime.Sec, p.Proc.P_starttime.Usec), nil
}

func captureProcessOwnership(ctx context.Context, c *Client, rec *sessionRecord) error {
	out, stderr, err := c.runDirect(ctx, false, "list-panes", "-s", "-t", rec.TmuxID, "-F", "#{pane_pid}")
	if err != nil {
		return fmt.Errorf("capture pane ownership: %w (%s)", err, stderr)
	}
	pids := []int{rec.Server.PID}
	for _, value := range strings.Fields(out) {
		pid, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		pids = append(pids, pid)
	}
	seen := map[int]bool{}
	for _, pid := range pids {
		sid, err := unix.Getsid(pid)
		if err != nil {
			return err
		}
		if seen[sid] {
			continue
		}
		leader, err := identifyProcess(sid)
		if err != nil {
			return err
		}
		rec.ProcessSessions = append(rec.ProcessSessions, processSession{Leader: leader, ID: sid})
		seen[sid] = true
	}
	return nil
}

func protectedProcesses(ctx context.Context, rec sessionRecord) ([]processIdentity, error) {
	if len(rec.ProcessSessions) == 0 {
		return nil, fmt.Errorf("session %q lacks process ownership metadata; restart it with the current binary", rec.Name)
	}
	snapshot, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil, err
	}
	var roots []int
	for _, info := range snapshot {
		pid := int(info.Proc.P_pid)
		if pid <= 1 || info.Proc.P_stat == 5 {
			continue
		}
		for _, owner := range rec.ProcessSessions {
			sid, err := unix.Getsid(pid)
			if err != nil || sid != owner.ID {
				continue
			}
			// A reused leader PID cannot grant ownership of its new session.
			if current, err := identifyProcess(owner.Leader.PID); err == nil && current != owner.Leader {
				continue
			}
			roots = append(roots, pid)
			break
		}
	}
	return descendants(ctx, roots)
}
