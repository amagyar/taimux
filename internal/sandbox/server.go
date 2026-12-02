package sandbox

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ServerSpec confines the server itself, not just the initial pane. Files are
// inherited by the launcher and must be closed by the caller after Start.
type ServerSpec struct {
	Driver string
	Args   []string
	Files  []*os.File
}

func (s *ServerSpec) Close() {
	for _, f := range s.Files {
		_ = f.Close()
	}
}

// NativeCleanupScope describes the termination scope guaranteed by native execution
// for the given driver and sandbox enabled state.
func NativeCleanupScope(driver string, enabled bool) string {
	if !enabled {
		return "process_tree"
	}
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "seatbelt":
		return "inherited_os_session"
	case "bwrap":
		return "pid_namespace"
	default:
		return "process_tree"
	}
}

// FullContainmentSupport reports whether full containment is verified and supported
// for the requested policy on the current host platform.
func FullContainmentSupport(p Policy) (string, error) {
	fullPolicy := p
	fullPolicy.Containment = ContainmentFull
	fullPolicy.Enabled = true
	if err := fullPolicy.Validate(); err != nil {
		return fullPolicy.EffectiveEngine(), err
	}
	return fullContainmentSupport(fullPolicy)
}

func fullContainmentSupport(p Policy) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	adapter, _, err := ResolveFullEngine(ctx, p, runtime.GOOS, OSCommandRunner{}, DefaultCapabilityMatrix)
	if err != nil {
		return p.EffectiveEngine(), err
	}
	return adapter.Engine, nil
}

// ServerSupport reports enforcement capability separately from installation.
func ServerSupport(p Policy) (string, error) {
	if err := p.Validate(); err != nil {
		return p.EffectiveContainment(), err
	}
	if p.EffectiveContainment() == ContainmentFull {
		return fullContainmentSupport(p)
	}
	name := strings.ToLower(strings.TrimSpace(p.Driver))
	if name == "" || name == "none" {
		return name, fmt.Errorf("enabled sandbox requires an enforcing driver; %q cannot protect a session", name)
	}
	drv, err := ResolveDriver(name, runtime.GOOS)
	if err != nil {
		return name, err
	}
	name = drv.Name()
	if !drv.Available() {
		return name, fmt.Errorf("sandbox driver %s is not installed", name)
	}
	switch name {
	case "seatbelt":
		if runtime.GOOS != "darwin" {
			return name, fmt.Errorf("Seatbelt requires macOS")
		}
	case "bwrap":
		if runtime.GOOS != "linux" {
			return name, fmt.Errorf("Bubblewrap requires Linux")
		}
		if p.AllowNetwork {
			return name, fmt.Errorf("protected Bubblewrap sessions currently require allow_network: false to deny connections to foreign local control sockets")
		}
	case "docker":
		return name, fmt.Errorf("protected Docker server transport is unsupported: the image must contain tmux and the requested shell, and the engine must expose an isolated control transport; pane-only docker run is not a security boundary")
	default:
		return name, fmt.Errorf("sandbox driver %s does not implement complete server and local-control isolation", name)
	}
	return name, nil
}

func ServerLaunch(ctx context.Context, tmuxBin, endpoint, runDir, protectedRoot string, p Policy, initialCommand string) (ServerSpec, error) {
	name, err := ServerSupport(p)
	if name == "docker" && err != nil && strings.Contains(err.Error(), "transport is unsupported") {
		image := p.DockerImage
		if image == "" {
			image = "alpine:latest"
		}
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if checkErr := CheckServerImage(func(name string, args ...string) *exec.Cmd { return exec.CommandContext(checkCtx, name, args...) }, image, initialCommand); checkErr != nil {
			return ServerSpec{}, checkErr
		}
	}
	if err != nil {
		return ServerSpec{}, err
	}
	command := []string{tmuxBin, "-D", "-S", endpoint, "-f", "/dev/null"}
	if name == "seatbelt" {
		profile := BuildSeatbeltProfile(p)
		quote := func(s string) string { s = strings.ReplaceAll(s, `\`, `\\`); return strings.ReplaceAll(s, `"`, `\"`) }
		// The registry stays protected even with a writable /tmp or ancestor path.
		profile += "\n(deny file-write* (subpath \"" + quote(protectedRoot) + "\"))\n"
		profile += "(deny file-write* (subpath \"" + quote(filepath.Dir(runDir)) + "\"))\n"
		profile += "(allow file-write* (subpath \"" + quote(runDir) + "\"))\n"
		// Host clients own the control transport. Confined descendants cannot
		// instruct an attached host client to execute a command. ENOENT lets
		// tmux bootstrap its listener without granting outbound socket access.
		profile += "(deny network-outbound (with errno ENOENT) (remote unix-socket))\n"
		profile += "(allow network-inbound (local unix-socket (path-literal \"" + quote(endpoint) + "\")))\n"
		return ServerSpec{Driver: name, Args: append([]string{"sandbox-exec", "-p", profile}, command...)}, nil
	}
	args := []string{"bwrap", "--ro-bind", "/", "/", "--unshare-pid", "--unshare-net", "--new-session", "--dev", "/dev", "--proc", "/proc"}
	for _, path := range resolveWritablePaths(p.WritablePaths, p.WorkDir) {
		args = append(args, "--bind", path, path)
	}
	// Apply these views AFTER writable overlays: /tmp or a workspace ancestor
	// must not restore foreign control sockets or the host registry.
	for _, path := range []string{"/tmp", "/run", protectedRoot} {
		if _, err := os.Stat(path); err == nil {
			args = append(args, "--tmpfs", path)
		}
	}
	// Restore explicitly selected workspace paths under private temporary views,
	// without restoring the entire host /tmp or /run socket namespace.
	writable := resolveWritablePaths(p.WritablePaths, p.WorkDir)
	for _, path := range writable {
		if strings.HasPrefix(path, "/tmp/") || strings.HasPrefix(path, "/run/") {
			args = append(args, "--bind", path, path)
		}
	}
	if p.WorkDir != "" && (strings.HasPrefix(p.WorkDir, "/tmp/") || strings.HasPrefix(p.WorkDir, "/run/")) {
		mode := "--ro-bind"
		for _, path := range writable {
			if p.WorkDir == path || strings.HasPrefix(p.WorkDir, path+"/") {
				mode = "--bind"
			}
		}
		args = append(args, mode, p.WorkDir, p.WorkDir)
	}
	// Never restore host state through a writable workspace overlay.
	args = append(args, "--tmpfs", protectedRoot)
	args = append(args, "--bind", runDir, runDir)
	if p.WorkDir != "" {
		args = append(args, "--chdir", p.WorkDir)
	}
	filter, err := connectFilter(runDir)
	if err != nil {
		return ServerSpec{}, err
	}
	args = append(args, "--seccomp", "3", "--")
	return ServerSpec{Driver: name, Args: append(args, command...), Files: []*os.File{filter}}, nil
}

// A private network namespace alone does not isolate pathname Unix sockets
// mounted inside a workspace. Deny connect in the server and all descendants;
// host clients can still connect to the confined server's listening socket.
// Restrict socket/socketpair too: connectionless UNIX datagrams can otherwise
// reach a foreign service through a mounted pathname without connect().
func connectFilter(runDir string) (*os.File, error) {
	var arch, connect, socket, socketpair uint32
	switch runtime.GOARCH {
	case "amd64":
		arch = 0xc000003e
		connect = 42
		socket = 41
		socketpair = 53
	case "arm64":
		arch = 0xc00000b7
		connect = 203
		socket = 198
		socketpair = 199
	default:
		return nil, fmt.Errorf("unsupported protected server architecture %s", runtime.GOARCH)
	}
	type instruction struct {
		Code   uint16
		JT, JF uint8
		K      uint32
	}
	filter := []instruction{
		{0x20, 0, 0, 4}, // load seccomp_data.arch
		{0x15, 1, 0, arch},
		{0x06, 0, 0, 0x80000000}, // kill wrong ABI
		{0x20, 0, 0, 0},          // load syscall number
		{0x35, 0, 1, 0x40000000}, // exclude x32 ABI on amd64
		{0x06, 0, 0, 0x80000000},
		{0x15, 0, 1, connect},
		{0x06, 0, 0, 0x00050002}, // ENOENT lets tmux reach its server-start path
		{0x15, 0, 1, 425},        // io_uring_setup
		{0x06, 0, 0, 0x00050001},
		{0x15, 0, 1, 426}, // io_uring_enter
		{0x06, 0, 0, 0x00050001},
		{0x15, 0, 1, 427}, // io_uring_register
		{0x06, 0, 0, 0x00050001},
		{0x15, 2, 0, socket},
		{0x15, 1, 0, socketpair},
		{0x06, 0, 0, 0x7fff0000}, // other syscalls
		{0x20, 0, 0, 16},         // args[0]: socket family
		{0x15, 0, 4, 1},          // only AF_UNIX; network is disabled
		{0x20, 0, 0, 24},         // args[1]: type and flags
		{0x54, 0, 0, 0x0f},       // SOCK_TYPE_MASK
		{0x15, 2, 0, 1},          // SOCK_STREAM is needed for tmux and local IPC
		{0x15, 1, 0, 5},          // SOCK_SEQPACKET still requires connect for foreign endpoints
		{0x06, 0, 0, 0x00050001}, // EPERM: includes UNIX datagram/raw and non-UNIX sockets
		{0x06, 0, 0, 0x7fff0000},
	}
	path := filepath.Join(runDir, "connect.bpf")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := binary.Write(f, binary.LittleEndian, filter); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// CheckServerImage provides actionable preflight errors without ever starting
// a pane-only container. It does not claim that image tools prove confinement.
func CheckServerImage(ctxCommand func(string, ...string) *exec.Cmd, image, shell string) error {
	out, err := ctxCommand("docker", "run", "--rm", "--network", "none", "--", image, "/bin/sh", "-c", "command -v tmux >/dev/null && command -v \"$1\" >/dev/null", "taimux-check", shell).CombinedOutput()
	if err != nil {
		return fmt.Errorf("Docker image must contain tmux and requested shell %s: %w (%s)", shell, err, strings.TrimSpace(string(out)))
	}
	return nil
}
