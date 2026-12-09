package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config represents the merged configuration for taimux.
type Config struct {
	Tmux       TmuxConfig       `yaml:"tmux"`
	Viewport   ViewportConfig   `yaml:"viewport"`
	Sandbox    SandboxConfig    `yaml:"sandbox"`
	Screenshot ScreenshotConfig `yaml:"screenshot"`
	Recording  RecordingConfig  `yaml:"recording"`
	Runtime    RuntimeConfig    `yaml:"runtime"`
	MCP        MCPConfig        `yaml:"mcp"`
	Provenance ConfigProvenance `yaml:"-"`
}

// MCPConfig configures host policy ceiling knobs for the MCP server.
// Project configs cannot weaken global values; trusted project configs may only
// tighten require_watcher from false to true.
type MCPConfig struct {
	AllowImageOverride bool `yaml:"allow_image_override" json:"allow_image_override"`
	AllowKillAll       bool `yaml:"allow_kill_all" json:"allow_kill_all"`
	RequireWatcher     bool `yaml:"require_watcher" json:"require_watcher"`
}

// ConfigProvenance records which config files were discovered, trusted, or ignored.
type ConfigProvenance struct {
	GlobalPath     string `json:"global_path,omitempty"`
	GlobalLoaded   bool   `json:"global_loaded"`
	ProjectPath    string `json:"project_path,omitempty"`
	ProjectDir     string `json:"project_dir,omitempty"`
	ProjectTrusted bool   `json:"project_trusted"`
	ProjectIgnored bool   `json:"project_ignored"`
}

// PolicyError indicates a config or policy ceiling violation.
type PolicyError struct {
	Field   string
	Message string
}

func (e *PolicyError) Error() string {
	return fmt.Sprintf("policy_violation (%s): %s", e.Field, e.Message)
}

type RuntimeConfig struct {
	MaxOutputBytes int64 `yaml:"max_output_bytes"`
}

// TmuxConfig configures the isolated tmux server and binary path.
type TmuxConfig struct {
	Binary string `yaml:"binary"`
	Socket string `yaml:"socket"`
}

// ViewportConfig configures the default fixed terminal dimensions.
type ViewportConfig struct {
	Cols int `yaml:"cols"`
	Rows int `yaml:"rows"`
}

// SandboxConfig configures process sandboxing for spawned sessions.
type SandboxConfig struct {
	Enabled       bool     `yaml:"enabled" json:"enabled"`
	Containment   string   `yaml:"containment" json:"containment"`
	Engine        string   `yaml:"engine" json:"engine"`
	Driver        string   `yaml:"driver" json:"driver"`
	AllowNetwork  bool     `yaml:"allow_network" json:"allow_network"`
	WritablePaths []string `yaml:"writable_paths" json:"writable_paths,omitempty"`
	Image         string   `yaml:"image" json:"image,omitempty"`
	DockerImage   string   `yaml:"docker_image" json:"docker_image,omitempty"`
	CustomCommand []string `yaml:"custom_command" json:"custom_command,omitempty"`
}

// ScreenshotConfig configures the built-in ANSI-to-PNG rasterizer.
type ScreenshotConfig struct {
	Font       string  `yaml:"font"`
	FontSize   float64 `yaml:"font_size"`
	ShowCursor bool    `yaml:"show_cursor"`
	Ruler      bool    `yaml:"ruler"`
	Theme      string  `yaml:"theme"`
	OutputDir  string  `yaml:"output_dir"`
}

// RecordingConfig configures the opt-in session flight recorder.
type RecordingConfig struct {
	Enabled    bool   `yaml:"enabled"`
	OutputDir  string `yaml:"output_dir"`
	IntervalMs int    `yaml:"interval_ms"`
}

// Overrides holds optional CLI flag overrides applied on top of YAML configs.
type Overrides struct {
	TmuxBinary         *string
	TmuxSocket         *string
	Cols               *int
	Rows               *int
	SandboxEnabled     *bool
	SandboxContainment *string
	SandboxEngine      *string
	SandboxImage       *string
	SandboxDriver      *string
	AllowNetwork       *bool
	Font               *string
	ShowCursor         *bool
	Ruler              *bool
	OutputDir          *string
	RecordingEnabled   *bool
	RecordingDir       *string
	RecordingIntMs     *int
}

// Default returns a Config populated with built-in defaults.
func Default() Config {
	return Config{
		Tmux: TmuxConfig{
			Binary: "",
			Socket: "taimux",
		},
		Viewport: ViewportConfig{
			Cols: 120,
			Rows: 36,
		},
		Sandbox: SandboxConfig{
			Enabled:       false,
			Containment:   "native",
			Engine:        "auto",
			Driver:        "auto",
			AllowNetwork:  true,
			WritablePaths: []string{".", "/tmp"},
			DockerImage:   "alpine:latest",
		},
		Screenshot: ScreenshotConfig{
			Font:       "",
			FontSize:   14.0,
			ShowCursor: true,
			Ruler:      false,
			Theme:      "dracula",
			OutputDir:  "/tmp/taimux-shots",
		},
		Recording: RecordingConfig{
			Enabled:    false,
			OutputDir:  ".taimux/recordings",
			IntervalMs: 100,
		},
		Runtime: RuntimeConfig{MaxOutputBytes: 256 << 20},
	}
}

// Load loads the default configuration, merges the global config file (if present),
// merges the nearest project-local .taimux.yaml starting at workDir (if present),
// and applies any non-nil CLI Overrides.
func Load(workDir string, overrides *Overrides) (Config, error) {
	globalPath := resolveGlobalConfigPath()
	return LoadFromPaths(globalPath, workDir, overrides)
}

// LoadFromPaths loads configuration using an explicit globalConfigPath and project search root workDir.
func LoadFromPaths(globalConfigPath string, workDir string, overrides *Overrides) (Config, error) {
	cfg := Default()

	if globalConfigPath != "" {
		cfg.Provenance.GlobalPath = globalConfigPath
		if _, statErr := os.Stat(globalConfigPath); statErr == nil {
			if err := mergeYAMLFile(&cfg, globalConfigPath); err != nil {
				return cfg, fmt.Errorf("load global config %s: %w", globalConfigPath, err)
			}
			cfg.Provenance.GlobalLoaded = true
		} else if !os.IsNotExist(statErr) {
			return cfg, fmt.Errorf("load global config %s: %w", globalConfigPath, statErr)
		}
	}

	if workDir != "" {
		if projectFile := findProjectConfig(workDir); projectFile != "" {
			projDir := filepath.Dir(projectFile)
			cfg.Provenance.ProjectPath = projectFile
			cfg.Provenance.ProjectDir = projDir
			trusted, err := IsDirTrusted(projDir)
			if err != nil {
				return cfg, fmt.Errorf("check trust for %s: %w", projDir, err)
			}
			if !trusted {
				cfg.Provenance.ProjectTrusted = false
				cfg.Provenance.ProjectIgnored = true
			} else {
				cfg.Provenance.ProjectTrusted = true
				if err := mergeTrustedProjectConfig(&cfg, projectFile, workDir); err != nil {
					return cfg, fmt.Errorf("load project config %s: %w", projectFile, err)
				}
			}
		}
	}

	if overrides != nil {
		cfg.ApplyOverrides(*overrides)
	}
	cfg.Sandbox.Containment = strings.ToLower(strings.TrimSpace(cfg.Sandbox.Containment))
	if cfg.Sandbox.Containment == "" {
		cfg.Sandbox.Containment = "native"
	}
	switch cfg.Sandbox.Containment {
	case "native", "full":
	default:
		return cfg, fmt.Errorf("sandbox.containment must be \"native\" or \"full\", got %q", cfg.Sandbox.Containment)
	}
	cfg.Sandbox.Engine = strings.ToLower(strings.TrimSpace(cfg.Sandbox.Engine))
	if cfg.Sandbox.Engine == "" {
		cfg.Sandbox.Engine = "auto"
	}
	switch cfg.Sandbox.Engine {
	case "auto", "podman", "docker":
	default:
		return cfg, fmt.Errorf("sandbox.engine must be \"auto\", \"podman\", or \"docker\", got %q", cfg.Sandbox.Engine)
	}
	if cfg.Runtime.MaxOutputBytes < 1 || cfg.Runtime.MaxOutputBytes > 1<<40 {
		return cfg, fmt.Errorf("runtime.max_output_bytes must be between 1 and 1099511627776")
	}

	return cfg, nil
}

type projectFileConfig struct {
	Tmux *struct {
		Binary *string `yaml:"binary"`
		Socket *string `yaml:"socket"`
	} `yaml:"tmux"`
	Viewport *struct {
		Cols *int `yaml:"cols"`
		Rows *int `yaml:"rows"`
	} `yaml:"viewport"`
	Sandbox *struct {
		Enabled       *bool     `yaml:"enabled"`
		Containment   *string   `yaml:"containment"`
		Engine        *string   `yaml:"engine"`
		Driver        *string   `yaml:"driver"`
		AllowNetwork  *bool     `yaml:"allow_network"`
		WritablePaths *[]string `yaml:"writable_paths"`
		Image         *string   `yaml:"image"`
		DockerImage   *string   `yaml:"docker_image"`
		CustomCommand *[]string `yaml:"custom_command"`
	} `yaml:"sandbox"`
	Screenshot *struct {
		Font       *string  `yaml:"font"`
		FontSize   *float64 `yaml:"font_size"`
		ShowCursor *bool    `yaml:"show_cursor"`
		Ruler      *bool    `yaml:"ruler"`
		Theme      *string  `yaml:"theme"`
		OutputDir  *string  `yaml:"output_dir"`
	} `yaml:"screenshot"`
	Recording *struct {
		Enabled    *bool   `yaml:"enabled"`
		OutputDir  *string `yaml:"output_dir"`
		IntervalMs *int    `yaml:"interval_ms"`
	} `yaml:"recording"`
	Runtime *struct {
		MaxOutputBytes *int64 `yaml:"max_output_bytes"`
	} `yaml:"runtime"`
	MCP *struct {
		AllowImageOverride *bool `yaml:"allow_image_override"`
		AllowKillAll       *bool `yaml:"allow_kill_all"`
		RequireWatcher     *bool `yaml:"require_watcher"`
	} `yaml:"mcp"`
}

func mergeTrustedProjectConfig(cfg *Config, path string, workDir string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var proj projectFileConfig
	if err := yaml.Unmarshal(data, &proj); err != nil {
		return err
	}

	// 1. Forbid executable paths in project config.
	if proj.Tmux != nil && proj.Tmux.Binary != nil && strings.TrimSpace(*proj.Tmux.Binary) != "" {
		return &PolicyError{Field: "tmux.binary", Message: "project config cannot set tmux.binary; configure it in global config or via --tmux-bin"}
	}
	if proj.Sandbox != nil && proj.Sandbox.CustomCommand != nil && len(*proj.Sandbox.CustomCommand) > 0 {
		return &PolicyError{Field: "sandbox.custom_command", Message: "project config cannot set sandbox.custom_command; configure it in global config"}
	}

	// 2. Forbid weakening MCP policy ceiling from project config.
	if proj.MCP != nil {
		if proj.MCP.AllowImageOverride != nil && *proj.MCP.AllowImageOverride && !cfg.MCP.AllowImageOverride {
			return &PolicyError{Field: "mcp.allow_image_override", Message: "project config cannot enable mcp.allow_image_override"}
		}
		if proj.MCP.AllowKillAll != nil && *proj.MCP.AllowKillAll && !cfg.MCP.AllowKillAll {
			return &PolicyError{Field: "mcp.allow_kill_all", Message: "project config cannot enable mcp.allow_kill_all"}
		}
		if proj.MCP.RequireWatcher != nil {
			if cfg.MCP.RequireWatcher && !*proj.MCP.RequireWatcher {
				return &PolicyError{Field: "mcp.require_watcher", Message: "project config cannot disable global mcp.require_watcher"}
			}
			cfg.MCP.RequireWatcher = *proj.MCP.RequireWatcher
		}
	}

	// 3. Enforce monotonic (tighten-only) sandbox policy merging.
	if proj.Sandbox != nil {
		if proj.Sandbox.Enabled != nil {
			if cfg.Sandbox.Enabled && !*proj.Sandbox.Enabled {
				return &PolicyError{Field: "sandbox.enabled", Message: "project config cannot disable global sandbox.enabled"}
			}
			cfg.Sandbox.Enabled = *proj.Sandbox.Enabled
		}
		if proj.Sandbox.AllowNetwork != nil {
			if !cfg.Sandbox.AllowNetwork && *proj.Sandbox.AllowNetwork {
				return &PolicyError{Field: "sandbox.allow_network", Message: "project config cannot enable sandbox.allow_network when global config disables it"}
			}
			cfg.Sandbox.AllowNetwork = *proj.Sandbox.AllowNetwork
		}
		if proj.Sandbox.Containment != nil {
			globalMode := strings.ToLower(strings.TrimSpace(cfg.Sandbox.Containment))
			if globalMode == "" {
				globalMode = "native"
			}
			projMode := strings.ToLower(strings.TrimSpace(*proj.Sandbox.Containment))
			if globalMode == "full" && projMode == "native" {
				return &PolicyError{Field: "sandbox.containment", Message: "project config cannot downgrade sandbox.containment from full to native"}
			}
			cfg.Sandbox.Containment = *proj.Sandbox.Containment
		}
		if proj.Sandbox.WritablePaths != nil {
			if cfg.Sandbox.Enabled {
				if err := validateWritablePathsSubset(workDir, cfg.Sandbox.WritablePaths, *proj.Sandbox.WritablePaths); err != nil {
					return err
				}
			}
			cfg.Sandbox.WritablePaths = append([]string(nil), (*proj.Sandbox.WritablePaths)...)
		}
		if proj.Sandbox.Engine != nil {
			cfg.Sandbox.Engine = *proj.Sandbox.Engine
		}
		if proj.Sandbox.Driver != nil {
			cfg.Sandbox.Driver = *proj.Sandbox.Driver
		}
		if proj.Sandbox.Image != nil {
			cfg.Sandbox.Image = *proj.Sandbox.Image
		}
		if proj.Sandbox.DockerImage != nil {
			cfg.Sandbox.DockerImage = *proj.Sandbox.DockerImage
		}
	}

	// 4. Merge safe non-executable settings.
	if proj.Tmux != nil && proj.Tmux.Socket != nil {
		cfg.Tmux.Socket = *proj.Tmux.Socket
	}
	if proj.Viewport != nil {
		if proj.Viewport.Cols != nil {
			cfg.Viewport.Cols = *proj.Viewport.Cols
		}
		if proj.Viewport.Rows != nil {
			cfg.Viewport.Rows = *proj.Viewport.Rows
		}
	}
	if proj.Screenshot != nil {
		if proj.Screenshot.Font != nil {
			cfg.Screenshot.Font = *proj.Screenshot.Font
		}
		if proj.Screenshot.FontSize != nil {
			cfg.Screenshot.FontSize = *proj.Screenshot.FontSize
		}
		if proj.Screenshot.ShowCursor != nil {
			cfg.Screenshot.ShowCursor = *proj.Screenshot.ShowCursor
		}
		if proj.Screenshot.Ruler != nil {
			cfg.Screenshot.Ruler = *proj.Screenshot.Ruler
		}
		if proj.Screenshot.Theme != nil {
			cfg.Screenshot.Theme = *proj.Screenshot.Theme
		}
		if proj.Screenshot.OutputDir != nil {
			cfg.Screenshot.OutputDir = *proj.Screenshot.OutputDir
		}
	}
	if proj.Recording != nil {
		if proj.Recording.Enabled != nil {
			cfg.Recording.Enabled = *proj.Recording.Enabled
		}
		if proj.Recording.OutputDir != nil {
			cfg.Recording.OutputDir = *proj.Recording.OutputDir
		}
		if proj.Recording.IntervalMs != nil {
			cfg.Recording.IntervalMs = *proj.Recording.IntervalMs
		}
	}
	if proj.Runtime != nil && proj.Runtime.MaxOutputBytes != nil {
		cfg.Runtime.MaxOutputBytes = *proj.Runtime.MaxOutputBytes
	}
	return nil
}

func resolvePolicyPath(workDir, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) && workDir != "" {
		p = filepath.Join(workDir, p)
	}
	abs, err := filepath.Abs(p)
	if err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	// Resolve the nearest existing ancestor so macOS /tmp -> /private/tmp symlinks match.
	cur := p
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Clean(filepath.Join(parts...))
		}
	}
	return filepath.Clean(p)
}

func validateWritablePathsSubset(workDir string, globalPaths, projectPaths []string) error {
	allowed := make([]string, 0, len(globalPaths))
	for _, g := range globalPaths {
		if r := resolvePolicyPath(workDir, g); r != "" {
			allowed = append(allowed, r)
		}
	}
	for _, p := range projectPaths {
		rp := resolvePolicyPath(workDir, p)
		if rp == "" {
			continue
		}
		inside := false
		for _, a := range allowed {
			if rp == a || strings.HasPrefix(rp, a+string(filepath.Separator)) {
				inside = true
				break
			}
		}
		if !inside {
			return &PolicyError{
				Field:   "sandbox.writable_paths",
				Message: fmt.Sprintf("project writable path %q (%s) is outside global writable_paths", p, rp),
			}
		}
	}
	return nil
}

// ApplyOverrides applies non-nil CLI flag overrides to the Config.
func (c *Config) ApplyOverrides(o Overrides) {
	if o.TmuxBinary != nil {
		c.Tmux.Binary = *o.TmuxBinary
	}
	if o.TmuxSocket != nil {
		c.Tmux.Socket = *o.TmuxSocket
	}
	if o.Cols != nil {
		c.Viewport.Cols = *o.Cols
	}
	if o.Rows != nil {
		c.Viewport.Rows = *o.Rows
	}
	if o.SandboxEnabled != nil {
		c.Sandbox.Enabled = *o.SandboxEnabled
	}
	if o.SandboxContainment != nil {
		c.Sandbox.Containment = *o.SandboxContainment
	}
	if o.SandboxEngine != nil {
		c.Sandbox.Engine = *o.SandboxEngine
	}
	if o.SandboxImage != nil {
		c.Sandbox.Image = *o.SandboxImage
	}
	if o.SandboxDriver != nil {
		c.Sandbox.Driver = *o.SandboxDriver
	}
	if o.AllowNetwork != nil {
		c.Sandbox.AllowNetwork = *o.AllowNetwork
	}
	if o.Font != nil {
		c.Screenshot.Font = *o.Font
	}
	if o.ShowCursor != nil {
		c.Screenshot.ShowCursor = *o.ShowCursor
	}
	if o.Ruler != nil {
		c.Screenshot.Ruler = *o.Ruler
	}
	if o.OutputDir != nil {
		c.Screenshot.OutputDir = *o.OutputDir
	}
	if o.RecordingEnabled != nil {
		c.Recording.Enabled = *o.RecordingEnabled
	}
	if o.RecordingDir != nil {
		c.Recording.OutputDir = *o.RecordingDir
	}
	if o.RecordingIntMs != nil {
		c.Recording.IntervalMs = *o.RecordingIntMs
	}
}

func resolveGlobalConfigPath() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "taimux", "config.yaml")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "taimux", "config.yaml")
}

func findProjectConfig(startDir string) string {
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return ""
	}
	for {
		for _, name := range []string{".taimux.yaml", ".taimux.yml"} {
			candidate := filepath.Join(dir, name)
			info, err := os.Stat(candidate)
			if err == nil && !info.IsDir() {
				return candidate
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func mergeYAMLFile(cfg *Config, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return err
	}
	return nil
}
