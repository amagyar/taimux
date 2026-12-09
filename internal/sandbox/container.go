package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// ContainerSocketPath is the private in-container tmux control socket path.
	ContainerSocketPath = "/run/taimux/tmux.sock"
	// ContainerRuntimeDir is the private in-container runtime directory (sockets, exec wrappers).
	ContainerRuntimeDir = "/run/taimux"
	// ContainerWorkspaceDir is the mapped workspace directory inside the container.
	ContainerWorkspaceDir = "/workspace"
)

// ContainerLaunchConfig configures launching a provisional dedicated session container.
type ContainerLaunchConfig struct {
	Namespace      string
	SessionID      string
	SessionName    string
	OwnershipLabel string
	PolicyVersion  int
	Policy         Policy
	Image          ImageProbeResult
	ProtectedRoot  string
}

// ContainerMount describes a single host->guest bind mount in the container policy plan.
type ContainerMount struct {
	HostPath  string
	GuestPath string
	ReadOnly  bool
}

// ContainerInspectInfo holds parsed runtime inspection data for one immutable container.
type ContainerInspectInfo struct {
	Exists   bool
	Running  bool
	Status   string
	ID       string
	Name     string
	ImageID  string
	PID      int
	ExitCode int
	Labels   map[string]string
}

// BuildContainerMounts computes the explicit, isolated bind-mount plan for a full-containment session.
// Host control sockets, host /tmp, host /run, and the host registry are never mounted.
func BuildContainerMounts(p Policy, protectedRoot string) ([]ContainerMount, string, error) {
	workDir := strings.TrimSpace(p.WorkDir)
	if workDir == "" {
		var err error
		workDir, err = os.Getwd()
		if err != nil {
			return nil, "", err
		}
	}
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, "", err
	}
	if eval, err := filepath.EvalSymlinks(absWorkDir); err == nil {
		absWorkDir = eval
	}

	if isForbiddenHostMount(absWorkDir, protectedRoot) {
		return nil, "", fmt.Errorf("refusing to mount protected or host-control path %q into container", absWorkDir)
	}

	writableResolved := resolveWritablePaths(p.WritablePaths, absWorkDir)
	workDirWritable := isPathCovered(absWorkDir, writableResolved)

	mounts := []ContainerMount{
		{
			HostPath:  absWorkDir,
			GuestPath: ContainerWorkspaceDir,
			ReadOnly:  !workDirWritable,
		},
	}

	seenHost := map[string]bool{absWorkDir: true}
	extraIdx := 0
	for _, raw := range p.WritablePaths {
		rawTrim := strings.TrimSpace(raw)
		if rawTrim == "" || rawTrim == "." || rawTrim == "/tmp" || rawTrim == "/private/tmp" {
			// "." is handled via /workspace; "/tmp" is a private per-container tmpfs.
			continue
		}
		abs := rawTrim
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(absWorkDir, abs)
		}
		abs = filepath.Clean(abs)
		if eval, err := filepath.EvalSymlinks(abs); err == nil {
			abs = eval
		}
		if seenHost[abs] {
			continue
		}
		if isForbiddenHostMount(abs, protectedRoot) {
			return nil, "", fmt.Errorf("refusing to mount forbidden host control/runtime path %q into container", abs)
		}
		// If it's inside workDir and workDir is already rw, no extra mount needed.
		if workDirWritable && (abs == absWorkDir || strings.HasPrefix(abs, absWorkDir+string(filepath.Separator))) {
			seenHost[abs] = true
			continue
		}
		// If it's inside a read-only workDir, overlay it writable at its relative /workspace path.
		if !workDirWritable && strings.HasPrefix(abs, absWorkDir+string(filepath.Separator)) {
			rel, relErr := filepath.Rel(absWorkDir, abs)
			if relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				mounts = append(mounts, ContainerMount{
					HostPath:  abs,
					GuestPath: filepath.ToSlash(filepath.Join(ContainerWorkspaceDir, rel)),
					ReadOnly:  false,
				})
				seenHost[abs] = true
				continue
			}
		}
		// External writable path: mount at a dedicated non-system guest path.
		guestPath := fmt.Sprintf("/writable/%d", extraIdx)
		extraIdx++
		mounts = append(mounts, ContainerMount{
			HostPath:  abs,
			GuestPath: guestPath,
			ReadOnly:  false,
		})
		seenHost[abs] = true
	}

	return mounts, absWorkDir, nil
}

func isPathCovered(target string, roots []string) bool {
	target = filepath.Clean(target)
	for _, r := range roots {
		r = filepath.Clean(r)
		if r == "" {
			continue
		}
		if target == r || strings.HasPrefix(target, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func isForbiddenHostMount(absPath, protectedRoot string) bool {
	clean := filepath.Clean(absPath)
	if protectedRoot != "" {
		pr := filepath.Clean(protectedRoot)
		if eval, err := filepath.EvalSymlinks(pr); err == nil {
			pr = eval
		}
		if clean == pr || strings.HasPrefix(clean, pr+string(filepath.Separator)) || strings.HasPrefix(pr, clean+string(filepath.Separator)) {
			return true
		}
	}
	for _, forbidden := range []string{
		"/",
		"/run",
		"/var/run",
		"/private/var/run",
		"/var/run/docker.sock",
		"/private/var/run/docker.sock",
		"/etc",
		"/proc",
		"/sys",
		"/dev",
	} {
		if clean == forbidden {
			return true
		}
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if eval, err := filepath.EvalSymlinks(home); err == nil {
			home = eval
		}
		for _, sub := range []string{".docker", ".local/share/containers", ".config/containers"} {
			fp := filepath.Join(home, sub)
			if clean == fp || strings.HasPrefix(clean, fp+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

// BuildContainerLaunchArgs builds the structured-argv `run -d` invocation for a dedicated
// full-containment session container.
func BuildContainerLaunchArgs(cfg ContainerLaunchConfig) ([]string, []ContainerMount, string, error) {
	return buildContainerLaunchArgsForOS(cfg, runtime.GOOS)
}

func buildContainerLaunchArgsForOS(cfg ContainerLaunchConfig, goos string) ([]string, []ContainerMount, string, error) {
	if err := cfg.Policy.Validate(); err != nil {
		return nil, nil, "", err
	}
	if cfg.Image.ImageID == "" || cfg.Image.TmuxPath == "" {
		return nil, nil, "", fmt.Errorf("incomplete verified image metadata for container launch")
	}
	mounts, hostWorkDir, err := BuildContainerMounts(cfg.Policy, cfg.ProtectedRoot)
	if err != nil {
		return nil, nil, "", err
	}

	runtimeTmpfs := ContainerRuntimeDir + ":rw,nosuid,nodev,mode=0700,size=64m"
	var userArgs []string
	if goos == "linux" && cfg.Policy.EffectiveEngine() == EngineDocker {
		uid, gid := os.Getuid(), os.Getgid()
		if uid > 0 {
			userArgs = []string{"--user", fmt.Sprintf("%d:%d", uid, gid)}
			runtimeTmpfs = fmt.Sprintf("%s:rw,nosuid,nodev,mode=0700,uid=%d,gid=%d,size=64m", ContainerRuntimeDir, uid, gid)
		}
	}

	args := []string{
		"run", "-d",
		"--init",
		"--read-only",
		"--cap-drop=ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", "256",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=256m",
		"--tmpfs", runtimeTmpfs,
		"--workdir", ContainerWorkspaceDir,
		"--label", "taimux.managed=true",
		"--label", "taimux.namespace=" + cfg.Namespace,
		"--label", "taimux.session_id=" + cfg.SessionID,
		"--label", "taimux.session_name=" + cfg.SessionName,
		"--label", "taimux.ownership=" + cfg.OwnershipLabel,
		"--label", fmt.Sprintf("taimux.policy_version=%d", cfg.PolicyVersion),
	}
	args = append(args, userArgs...)
	if !cfg.Policy.AllowNetwork {
		args = append(args, "--network", "none")
	}
	for _, m := range mounts {
		spec := fmt.Sprintf("type=bind,src=%s,dst=%s", m.HostPath, m.GuestPath)
		if m.ReadOnly {
			spec += ",readonly"
		}
		args = append(args, "--mount", spec)
	}
	if goos == "linux" {
		for _, mask := range discoverHostSocketMasks(mounts) {
			args = append(args, "--mount", fmt.Sprintf("type=bind,src=%s,dst=%s,readonly", mask.HostPath, mask.GuestPath))
		}
	}
	args = append(args,
		"--entrypoint", cfg.Image.TmuxPath,
		cfg.Image.ImageID,
		"-D", "-S", ContainerSocketPath, "-f", "/dev/null",
	)
	return args, mounts, hostWorkDir, nil
}

// discoverHostSocketMasks scans mounted host paths on shared-kernel Linux hosts for
// pre-existing Unix domain sockets (S_IFSOCK) and returns read-only /dev/null bind
// mounts that mask those paths inside the container.
func discoverHostSocketMasks(mounts []ContainerMount) []ContainerMount {
	var masks []ContainerMount
	seenGuest := make(map[string]bool)
	addMask := func(guestPath string) {
		if guestPath == "" || seenGuest[guestPath] {
			return
		}
		seenGuest[guestPath] = true
		masks = append(masks, ContainerMount{
			HostPath:  "/dev/null",
			GuestPath: guestPath,
			ReadOnly:  true,
		})
	}

	for _, m := range mounts {
		info, err := os.Lstat(m.HostPath)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSocket != 0 {
			addMask(m.GuestPath)
			continue
		}
		if !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(m.HostPath, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.Type()&os.ModeSocket != 0 {
				rel, relErr := filepath.Rel(m.HostPath, p)
				if relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
					guestPath := filepath.ToSlash(filepath.Join(m.GuestPath, rel))
					addMask(guestPath)
				}
			}
			return nil
		})
	}
	return masks
}

// LaunchProvisionalContainer starts a dedicated container running the foreground tmux server
// and verifies runtime ownership and socket readiness before returning the immutable container ID.
// If readiness fails, the provisional container is cleaned up by its immutable container ID.
func LaunchProvisionalContainer(ctx context.Context, adapter *EngineAdapter, cfg ContainerLaunchConfig) (string, string, error) {
	if adapter != nil && adapter.Engine != "" && (cfg.Policy.Engine == "" || cfg.Policy.Engine == EngineAuto) {
		cfg.Policy.Engine = adapter.Engine
	}
	args, _, hostWorkDir, err := BuildContainerLaunchArgs(cfg)
	if err != nil {
		return "", "", err
	}
	stdout, stderr, err := adapter.Run(ctx, args...)
	if err != nil {
		return "", "", fmt.Errorf("launch contained tmux server failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	containerID := strings.TrimSpace(stdout)
	if containerID == "" {
		return "", "", fmt.Errorf("container runtime returned empty container ID")
	}

	cleanup := func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = ForceRemoveContainer(cleanCtx, adapter, containerID)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		info, inspErr := InspectContainer(ctx, adapter, containerID)
		if inspErr != nil {
			cleanup()
			return "", "", fmt.Errorf("verify provisional container %s: %w", containerID, inspErr)
		}
		if !info.Exists || !info.Running {
			logs, _, _ := adapter.Run(context.Background(), "logs", containerID)
			cleanup()
			return "", "", fmt.Errorf("provisional container %s exited before readiness (status=%s, exit=%d): %s", containerID, info.Status, info.ExitCode, strings.TrimSpace(logs))
		}
		if info.ID != "" && info.ID != containerID {
			cleanup()
			return "", "", fmt.Errorf("provisional container ID mismatch: expected %s, got %s", containerID, info.ID)
		}
		if info.Labels["taimux.session_id"] != cfg.SessionID || info.Labels["taimux.ownership"] != cfg.OwnershipLabel {
			cleanup()
			return "", "", fmt.Errorf("provisional container %s ownership labels mismatch", containerID)
		}
		// Check whether the tmux Unix listener socket is ready inside /run/taimux.
		_, _, sockErr := adapter.Run(ctx, "exec", containerID, "test", "-S", ContainerSocketPath)
		if sockErr == nil {
			return containerID, hostWorkDir, nil
		}
		if time.Now().After(deadline) {
			cleanup()
			return "", "", fmt.Errorf("timed out waiting for contained tmux server socket in container %s", containerID)
		}
		select {
		case <-ctx.Done():
			cleanup()
			return "", "", ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// InspectContainer queries the container runtime for an exact immutable container ID.
// Returns Exists=false, err=nil when the runtime confirms the container does not exist.
// Returns a non-nil error if the runtime itself is unreachable or returns malformed data.
func InspectContainer(ctx context.Context, adapter *EngineAdapter, containerID string) (ContainerInspectInfo, error) {
	containerID = strings.TrimSpace(containerID)
	if containerID == "" {
		return ContainerInspectInfo{}, fmt.Errorf("empty container ID")
	}
	stdout, stderr, err := adapter.Run(ctx, "inspect", "--format", "json", containerID)
	if err != nil {
		lower := strings.ToLower(stderr + " " + stdout)
		if strings.Contains(lower, "no such container") ||
			strings.Contains(lower, "no such object") ||
			strings.Contains(lower, "no container with name or id") {
			return ContainerInspectInfo{Exists: false}, nil
		}
		return ContainerInspectInfo{}, fmt.Errorf("inspect container %s failed: %w (%s)", containerID, err, strings.TrimSpace(stderr))
	}

	var entries []struct {
		ID    string `json:"Id"`
		Name  string `json:"Name"`
		Image string `json:"Image"`
		State struct {
			Running  bool   `json:"Running"`
			Status   string `json:"Status"`
			Pid      int    `json:"Pid"`
			ExitCode int    `json:"ExitCode"`
		} `json:"State"`
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err := json.Unmarshal([]byte(stdout), &entries); err != nil {
		return ContainerInspectInfo{}, fmt.Errorf("parse container inspect JSON for %s: %w", containerID, err)
	}
	if len(entries) == 0 {
		return ContainerInspectInfo{Exists: false}, nil
	}
	e := entries[0]
	return ContainerInspectInfo{
		Exists:   true,
		Running:  e.State.Running,
		Status:   e.State.Status,
		ID:       e.ID,
		Name:     strings.TrimPrefix(e.Name, "/"),
		ImageID:  e.Image,
		PID:      e.State.Pid,
		ExitCode: e.State.ExitCode,
		Labels:   e.Config.Labels,
	}, nil
}

// ForceRemoveContainer forcefully stops and removes an exact immutable container ID
// and verifies via runtime inspection that it is no longer running.
func ForceRemoveContainer(ctx context.Context, adapter *EngineAdapter, containerID string) error {
	containerID = strings.TrimSpace(containerID)
	if containerID == "" {
		return fmt.Errorf("empty container ID")
	}
	// First inspect to see if already absent.
	info, err := InspectContainer(ctx, adapter, containerID)
	if err != nil {
		return fmt.Errorf("unconfirmed termination: %w", err)
	}
	if !info.Exists {
		return nil
	}
	if info.Running {
		// Kill immediately to terminate the entire PID namespace including setsid daemons.
		_, _, _ = adapter.Run(ctx, "kill", containerID)
	}
	// Remove the container regardless of prior state.
	_, rmStderr, rmErr := adapter.Run(ctx, "rm", "-f", containerID)

	// Confirm via runtime inspection (never trust rm exit code alone).
	deadline := time.Now().Add(5 * time.Second)
	for {
		after, inspErr := InspectContainer(ctx, adapter, containerID)
		if inspErr != nil {
			return fmt.Errorf("unconfirmed termination after stop/remove of %s: %w", containerID, inspErr)
		}
		if !after.Exists {
			return nil
		}
		if !after.Running {
			// Container stopped; attempt one more rm if still present.
			_, _, _ = adapter.Run(ctx, "rm", "-f", containerID)
			finalCheck, finalErr := InspectContainer(ctx, adapter, containerID)
			if finalErr == nil && (!finalCheck.Exists || !finalCheck.Running) {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("container %s still running after forced termination (rm err: %v, %s)", containerID, rmErr, strings.TrimSpace(rmStderr))
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("unconfirmed termination of %s: %w", containerID, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}
