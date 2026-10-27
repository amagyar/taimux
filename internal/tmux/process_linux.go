package tmux

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func processStart(pid int) (string, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", err
	}
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 {
		return "", fmt.Errorf("invalid process stat")
	}
	fields := strings.Fields(string(data[i+1:]))
	if len(fields) < 20 || fields[0] == "Z" {
		return "", fmt.Errorf("process ended")
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(boot)) + "." + fields[19], nil
}

func pidNamespace(pid int) (uint64, error) {
	info, err := os.Stat("/proc/" + strconv.Itoa(pid) + "/ns/pid")
	if err != nil {
		return 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("PID namespace identity unavailable")
	}
	return stat.Ino, nil
}

func captureProcessOwnership(ctx context.Context, _ *Client, rec *sessionRecord) error {
	hostNamespace, err := pidNamespace(os.Getpid())
	if err != nil {
		return err
	}
	ids, err := descendants(ctx, []int{rec.Server.PID})
	if err != nil {
		return err
	}
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		ns, err := pidNamespace(id.PID)
		if err == nil && ns != hostNamespace {
			rec.PIDNamespace = ns
			rec.NamespaceLeader = id
			return nil
		}
	}
	return fmt.Errorf("protected server has no isolated PID namespace")
}

func protectedProcesses(ctx context.Context, rec sessionRecord) ([]processIdentity, error) {
	// Namespace membership survives both reparenting and launcher exit. Read
	// only process metadata; never interpret a pane's namespace PID as a host PID.
	if rec.PIDNamespace == 0 {
		return nil, fmt.Errorf("session %q lacks PID namespace ownership metadata; restart it with the current binary", rec.Name)
	}
	if current, err := identifyProcess(rec.NamespaceLeader.PID); err == nil && current != rec.NamespaceLeader {
		return nil, fmt.Errorf("PID namespace leader identity changed")
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var roots []int
	if rec.Server.matches() {
		roots = append(roots, rec.Server.PID)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 {
			continue
		}
		info, err := os.Stat("/proc/" + entry.Name())
		if err != nil {
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != os.Getuid() {
			continue
		}
		if ns, err := pidNamespace(pid); err == nil && ns == rec.PIDNamespace {
			roots = append(roots, pid)
		}
	}
	return descendants(ctx, roots)
}
