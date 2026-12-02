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
	Enabled       bool     `yaml:"enabled"`
	Containment   string   `yaml:"containment"`
	Engine        string   `yaml:"engine"`
	Driver        string   `yaml:"driver"`
	AllowNetwork  bool     `yaml:"allow_network"`
	WritablePaths []string `yaml:"writable_paths"`
	Image         string   `yaml:"image"`
	DockerImage   string   `yaml:"docker_image"`
	CustomCommand []string `yaml:"custom_command"`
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
		if err := mergeYAMLFile(&cfg, globalConfigPath); err != nil {
			return cfg, fmt.Errorf("load global config %s: %w", globalConfigPath, err)
		}
	}

	if workDir != "" {
		if projectFile := findProjectConfig(workDir); projectFile != "" {
			if err := mergeYAMLFile(&cfg, projectFile); err != nil {
				return cfg, fmt.Errorf("load project config %s: %w", projectFile, err)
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
