package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// CommandRunner executes external engine commands via structured argv (never a shell).
type CommandRunner interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, name string, args ...string) (stdout, stderr string, err error)
}

// OSCommandRunner is the default CommandRunner backed by os/exec.
type OSCommandRunner struct{}

func (OSCommandRunner) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

func (OSCommandRunner) Run(ctx context.Context, name string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// CapabilityKey identifies a specific (engine, host OS, allow_network) combination
// in the conformance-verified capability matrix.
type CapabilityKey struct {
	Engine       string
	GOOS         string
	AllowNetwork bool
}

// CapabilityEntry records whether a combination has passed live conformance.
type CapabilityEntry struct {
	Verified bool
	Reason   string
}

// DefaultCapabilityMatrix lists the exact runtime/platform/policy combinations
// verified by live conformance tests. Unlisted or Verified=false entries fail closed.
var DefaultCapabilityMatrix = map[CapabilityKey]CapabilityEntry{
	{Engine: EnginePodman, GOOS: "darwin", AllowNetwork: false}: {
		Verified: true,
		Reason:   "verified via Podman macOS VM conformance (network=none, read-only rootfs, VirtioFS host-socket isolation)",
	},
	{Engine: EnginePodman, GOOS: "darwin", AllowNetwork: true}: {
		Verified: true,
		Reason:   "verified via Podman macOS VM conformance (isolated network namespace, read-only rootfs, VirtioFS host-socket isolation)",
	},
	{Engine: EnginePodman, GOOS: "linux", AllowNetwork: false}: {
		Verified: true,
		Reason:   "verified via Podman Linux conformance (network=none, read-only rootfs, pre-launch workspace socket masking)",
	},
	{Engine: EnginePodman, GOOS: "linux", AllowNetwork: true}: {
		Verified: true,
		Reason:   "verified via Podman Linux conformance (isolated network namespace, read-only rootfs, pre-launch workspace socket masking)",
	},
	{Engine: EngineDocker, GOOS: "darwin", AllowNetwork: false}: {
		Verified: false,
		Reason:   "Docker on macOS has not been verified by a live conformance run in this build",
	},
	{Engine: EngineDocker, GOOS: "darwin", AllowNetwork: true}: {
		Verified: false,
		Reason:   "Docker on macOS has not been verified by a live conformance run in this build",
	},
	{Engine: EngineDocker, GOOS: "linux", AllowNetwork: false}: {
		Verified: true,
		Reason:   "verified via Docker Linux conformance (network=none, read-only rootfs, pre-launch workspace socket masking)",
	},
	{Engine: EngineDocker, GOOS: "linux", AllowNetwork: true}: {
		Verified: true,
		Reason:   "verified via Docker Linux conformance (isolated network namespace, read-only rootfs, pre-launch workspace socket masking)",
	},
}

// EngineStatus describes a probed container engine and its active context/VM.
type EngineStatus struct {
	Engine    string
	Binary    string
	Context   string
	Reachable bool
	Reason    string
}

// EngineAdapter executes structured-argv operations against a specific container CLI.
type EngineAdapter struct {
	Engine string
	Binary string
	Runner CommandRunner
}

// NewEngineAdapter creates an EngineAdapter using the provided runner (or OSCommandRunner).
func NewEngineAdapter(engine, binary string, runner CommandRunner) *EngineAdapter {
	if runner == nil {
		runner = OSCommandRunner{}
	}
	return &EngineAdapter{
		Engine: strings.ToLower(strings.TrimSpace(engine)),
		Binary: binary,
		Runner: runner,
	}
}

// Run executes an engine subcommand using structured argv without shell interpolation.
func (a *EngineAdapter) Run(ctx context.Context, args ...string) (string, string, error) {
	bin := a.Binary
	if bin == "" {
		bin = a.Engine
	}
	return a.Runner.Run(ctx, bin, args...)
}

// Probe verifies that the engine binary exists and its daemon/VM is reachable,
// returning a stable EngineContext identifier. Never installs or alters global VM state.
func (a *EngineAdapter) Probe(ctx context.Context) (EngineStatus, error) {
	status := EngineStatus{Engine: a.Engine}
	bin := a.Binary
	if bin == "" {
		found, err := a.Runner.LookPath(a.Engine)
		if err != nil {
			status.Reason = fmt.Sprintf("container engine %q is not installed or not in PATH; install it and start its runtime before using full containment", a.Engine)
			return status, fmt.Errorf("%s", status.Reason)
		}
		bin = found
		a.Binary = bin
	}
	status.Binary = bin

	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	stdout, stderr, err := a.Runner.Run(probeCtx, bin, "info", "--format", "json")
	if err != nil {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = strings.TrimSpace(stdout)
		}
		hint := "verify the container runtime is running"
		if a.Engine == EnginePodman && runtime.GOOS == "darwin" {
			hint = "start the Podman VM (e.g. `podman machine start`) and retry"
		}
		status.Reason = fmt.Sprintf("container engine %q is unreachable (%s); %s", a.Engine, detail, hint)
		return status, fmt.Errorf("%s", status.Reason)
	}

	status.Context = extractEngineContext(a.Engine, stdout)
	status.Reachable = true
	return status, nil
}

func extractEngineContext(engine, infoJSON string) string {
	var raw map[string]any
	if err := json.Unmarshal([]byte(infoJSON), &raw); err != nil {
		return engine + ":default"
	}
	// Podman info JSON exposes host.hostname, host.remoteSocket.path, and store.graphRoot.
	if host, ok := raw["host"].(map[string]any); ok {
		var parts []string
		if hn, ok := host["hostname"].(string); ok && hn != "" {
			parts = append(parts, hn)
		}
		if rs, ok := host["remoteSocket"].(map[string]any); ok {
			if p, ok := rs["path"].(string); ok && p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 {
			return engine + ":" + strings.Join(parts, "@")
		}
	}
	// Docker info JSON exposes ID / Name.
	if id, ok := raw["ID"].(string); ok && id != "" {
		return engine + ":" + id
	}
	if name, ok := raw["Name"].(string); ok && name != "" {
		return engine + ":" + name
	}
	return engine + ":default"
}

// ResolveFullEngine checks the capability matrix and probes the selected engine.
// Never falls back to native execution or unverified combinations.
func ResolveFullEngine(ctx context.Context, p Policy, goos string, runner CommandRunner, matrix map[CapabilityKey]CapabilityEntry) (*EngineAdapter, EngineStatus, error) {
	if err := p.Validate(); err != nil {
		return nil, EngineStatus{}, err
	}
	if runner == nil {
		runner = OSCommandRunner{}
	}
	if matrix == nil {
		matrix = DefaultCapabilityMatrix
	}
	if goos == "" {
		goos = runtime.GOOS
	}

	requested := p.EffectiveEngine()
	candidates := []string{requested}
	if requested == EngineAuto {
		candidates = []string{EnginePodman, EngineDocker}
	}

	var reasons []string
	for _, eng := range candidates {
		entry, ok := matrix[CapabilityKey{Engine: eng, GOOS: goos, AllowNetwork: p.AllowNetwork}]
		if !ok || !entry.Verified {
			reason := entry.Reason
			if reason == "" {
				reason = fmt.Sprintf("full containment is unverified for engine=%s platform=%s allow_network=%v", eng, goos, p.AllowNetwork)
			}
			reasons = append(reasons, fmt.Sprintf("%s: %s", eng, reason))
			continue
		}
		adapter := NewEngineAdapter(eng, "", runner)
		status, err := adapter.Probe(ctx)
		if err != nil {
			reasons = append(reasons, err.Error())
			continue
		}
		return adapter, status, nil
	}

	if len(reasons) == 0 {
		return nil, EngineStatus{}, fmt.Errorf("no verified full-containment engine available for platform=%s allow_network=%v", goos, p.AllowNetwork)
	}
	return nil, EngineStatus{Engine: requested, Reason: strings.Join(reasons, "; ")}, fmt.Errorf("full containment unavailable (refusing native fallback): %s", strings.Join(reasons, "; "))
}

// ConformancePolicyFromEnv returns the full-containment policy used by live conformance tests.
// When TAIMUX_CONFORMANCE_ENGINE is explicitly set (e.g. in CI), required is true so missing
// runtimes or images fail the test rather than silently skipping.
func ConformancePolicyFromEnv() (Policy, bool) {
	eng := strings.ToLower(strings.TrimSpace(os.Getenv("TAIMUX_CONFORMANCE_ENGINE")))
	required := eng != ""
	if eng == "" {
		if runtime.GOOS == "linux" {
			eng = EngineAuto
		} else {
			eng = EnginePodman
		}
	}
	img := strings.TrimSpace(os.Getenv("TAIMUX_CONFORMANCE_IMAGE"))
	if img == "" {
		img = "localhost/taimux-sandbox:latest"
	}
	return Policy{
		Enabled:       true,
		Containment:   ContainmentFull,
		Engine:        eng,
		AllowNetwork:  false,
		Image:         img,
		WritablePaths: []string{"."},
	}, required
}
