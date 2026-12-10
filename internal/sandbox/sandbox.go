package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/amagyar/taimux/internal/config"
)

const (
	ContainmentNative = "native"
	ContainmentFull   = "full"

	EngineAuto   = "auto"
	EnginePodman = "podman"
	EngineDocker = "docker"
)

// Policy defines the filesystem and network constraints applied when wrapping a command.
type Policy struct {
	Enabled       bool
	Containment   string
	Engine        string
	Driver        string
	AllowNetwork  bool
	WritablePaths []string
	WorkDir       string
	Image         string
	DockerImage   string
	CustomCommand []string
}

// EffectiveContainment returns the normalized containment mode, defaulting to native.
func (p Policy) EffectiveContainment() string {
	c := strings.ToLower(strings.TrimSpace(p.Containment))
	if c == "" {
		return ContainmentNative
	}
	return c
}

// EffectiveEngine returns the normalized full-containment engine selector, defaulting to auto.
func (p Policy) EffectiveEngine() string {
	e := strings.ToLower(strings.TrimSpace(p.Engine))
	if e == "" {
		return EngineAuto
	}
	return e
}

// EffectiveImage returns the configured OCI image, preferring Image over DockerImage.
func (p Policy) EffectiveImage() string {
	if img := strings.TrimSpace(p.Image); img != "" {
		return img
	}
	if img := strings.TrimSpace(p.DockerImage); img != "" {
		return img
	}
	return "alpine:latest"
}

// Validate checks for invalid or contradictory containment and sandbox settings.
func (p Policy) Validate() error {
	containment := p.EffectiveContainment()
	switch containment {
	case ContainmentNative, ContainmentFull:
	default:
		return fmt.Errorf("invalid sandbox containment mode %q: must be %q or %q", p.Containment, ContainmentNative, ContainmentFull)
	}
	engine := p.EffectiveEngine()
	switch engine {
	case EngineAuto, EnginePodman, EngineDocker:
	default:
		return fmt.Errorf("invalid sandbox engine %q: must be %q, %q, or %q", p.Engine, EngineAuto, EnginePodman, EngineDocker)
	}
	if containment == ContainmentFull && !p.Enabled {
		return fmt.Errorf("full containment requires sandboxing to be enabled (sandbox.enabled: true); refusing to run unrestricted or fall back to native")
	}
	return nil
}

// PolicyFromConfig constructs a sandbox Policy from config.SandboxConfig and a working directory.
func PolicyFromConfig(cfg config.SandboxConfig, workDir string) Policy {
	writable := cfg.WritablePaths
	if len(writable) == 0 {
		writable = []string{".", "/tmp"}
	}
	img := strings.TrimSpace(cfg.Image)
	if img == "" {
		img = strings.TrimSpace(cfg.DockerImage)
	}
	if img == "" {
		img = "alpine:latest"
	}
	containment := strings.ToLower(strings.TrimSpace(cfg.Containment))
	if containment == "" {
		containment = ContainmentNative
	}
	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	if engine == "" {
		engine = EngineAuto
	}
	return Policy{
		Enabled:       cfg.Enabled,
		Containment:   containment,
		Engine:        engine,
		Driver:        cfg.Driver,
		AllowNetwork:  cfg.AllowNetwork,
		WritablePaths: writable,
		WorkDir:       workDir,
		Image:         img,
		DockerImage:   img,
		CustomCommand: cfg.CustomCommand,
	}
}

// SandboxDriver wraps a command slice with OS or container sandboxing arguments.
type SandboxDriver interface {
	Name() string
	Available() bool
	WrapCommand(cmd []string, policy Policy) ([]string, error)
}

// Wrap resolves the configured SandboxDriver and wraps cmd if sandboxing is enabled.
func Wrap(cmd []string, policy Policy) ([]string, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	if !policy.Enabled || policy.Driver == "none" || policy.Driver == "" {
		return append([]string(nil), cmd...), nil
	}
	drv, err := ResolveDriver(policy.Driver, runtime.GOOS)
	if err != nil {
		return nil, err
	}
	return drv.WrapCommand(cmd, policy)
}

// ResolveDriver returns the SandboxDriver for the given driver name and OS.
func ResolveDriver(driverName string, goos string) (SandboxDriver, error) {
	switch strings.ToLower(strings.TrimSpace(driverName)) {
	case "", "none":
		return &NoneDriver{}, nil
	case "auto":
		switch goos {
		case "darwin":
			return &SeatbeltDriver{}, nil
		case "linux":
			return &BwrapDriver{}, nil
		default:
			return nil, fmt.Errorf("unsupported OS %q for sandbox driver auto", goos)
		}
	case "seatbelt":
		return &SeatbeltDriver{}, nil
	case "bwrap":
		return &BwrapDriver{}, nil
	case "docker":
		return &DockerDriver{}, nil
	case "custom":
		return &CustomDriver{}, nil
	default:
		return nil, fmt.Errorf("unknown sandbox driver %q", driverName)
	}
}

// resolveWritablePaths expands relative paths against workDir and also includes symlink-resolved paths.
func resolveWritablePaths(paths []string, workDir string) []string {
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	seen := make(map[string]bool)
	var out []string
	addPath := func(p string) {
		p = filepath.Clean(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	for _, raw := range paths {
		if raw == "" {
			continue
		}
		abs := raw
		if !filepath.IsAbs(abs) && workDir != "" {
			abs = filepath.Join(workDir, raw)
		} else if absAttr, err := filepath.Abs(abs); err == nil {
			abs = absAttr
		}
		addPath(abs)
		if eval, err := filepath.EvalSymlinks(abs); err == nil {
			addPath(eval)
		}
	}
	return out
}

// NoneDriver performs no sandboxing.
type NoneDriver struct{}

func (d *NoneDriver) Name() string    { return "none" }
func (d *NoneDriver) Available() bool { return true }
func (d *NoneDriver) WrapCommand(cmd []string, _ Policy) ([]string, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	return append([]string(nil), cmd...), nil
}

// SeatbeltDriver wraps commands using macOS sandbox-exec.
type SeatbeltDriver struct{}

func (d *SeatbeltDriver) Name() string { return "seatbelt" }
func (d *SeatbeltDriver) Available() bool {
	_, err := exec.LookPath("sandbox-exec")
	return err == nil
}

func (d *SeatbeltDriver) WrapCommand(cmd []string, policy Policy) ([]string, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	profile := BuildSeatbeltProfile(policy)
	wrapped := make([]string, 0, 3+len(cmd))
	wrapped = append(wrapped, "sandbox-exec", "-p", profile)
	wrapped = append(wrapped, cmd...)
	return wrapped, nil
}

// BuildSeatbeltProfile constructs the macOS Seatbelt SBPL policy string.
func BuildSeatbeltProfile(policy Policy) string {
	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write* (literal \"/dev/null\") (literal \"/dev/tty\") (literal \"/dev/ptmx\") (regex #\"^/dev/ttys[0-9]+$\"))\n")

	for _, p := range resolveWritablePaths(policy.WritablePaths, policy.WorkDir) {
		escaped := strings.ReplaceAll(p, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		b.WriteString(fmt.Sprintf("(allow file-write* (subpath \"%s\"))\n", escaped))
	}

	if !policy.AllowNetwork {
		b.WriteString("(deny network*)\n")
	}
	return b.String()
}

// BwrapDriver wraps commands using Linux bubblewrap (bwrap).
type BwrapDriver struct{}

func (d *BwrapDriver) Name() string { return "bwrap" }
func (d *BwrapDriver) Available() bool {
	_, err := exec.LookPath("bwrap")
	return err == nil
}

func (d *BwrapDriver) WrapCommand(cmd []string, policy Policy) ([]string, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	args := []string{
		"bwrap",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
	}
	for _, p := range resolveWritablePaths(policy.WritablePaths, policy.WorkDir) {
		args = append(args, "--bind", p, p)
	}
	if !policy.AllowNetwork {
		args = append(args, "--unshare-net")
	}
	if policy.WorkDir != "" {
		args = append(args, "--chdir", policy.WorkDir)
	}
	args = append(args, "--")
	args = append(args, cmd...)
	return args, nil
}

// DockerDriver wraps commands in a transient Docker container.
type DockerDriver struct{}

func (d *DockerDriver) Name() string { return "docker" }
func (d *DockerDriver) Available() bool {
	_, err := exec.LookPath("docker")
	return err == nil
}

func (d *DockerDriver) WrapCommand(cmd []string, policy Policy) ([]string, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	image := policy.DockerImage
	if image == "" {
		image = "alpine:latest"
	}
	args := []string{"docker", "run", "--rm", "-i"}
	if !policy.AllowNetwork {
		args = append(args, "--network", "none")
	}
	for _, p := range resolveWritablePaths(policy.WritablePaths, policy.WorkDir) {
		args = append(args, "-v", fmt.Sprintf("%s:%s:rw", p, p))
	}
	if policy.WorkDir != "" {
		args = append(args, "-w", policy.WorkDir)
	}
	args = append(args, image)
	args = append(args, cmd...)
	return args, nil
}

// CustomDriver wraps commands with a user-defined command prefix.
type CustomDriver struct{}

func (d *CustomDriver) Name() string { return "custom" }
func (d *CustomDriver) Available() bool {
	return true
}

func (d *CustomDriver) WrapCommand(cmd []string, policy Policy) ([]string, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	if len(policy.CustomCommand) == 0 {
		return nil, fmt.Errorf("custom sandbox driver requires non-empty custom_command")
	}
	wrapped := make([]string, 0, len(policy.CustomCommand)+len(cmd))
	wrapped = append(wrapped, policy.CustomCommand...)
	wrapped = append(wrapped, cmd...)
	return wrapped, nil
}
