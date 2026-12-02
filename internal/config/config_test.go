package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	cfg := Default()
	if cfg.Viewport.Cols != 120 || cfg.Viewport.Rows != 36 {
		t.Fatalf("unexpected default viewport: %+v", cfg.Viewport)
	}
	if cfg.Tmux.Socket != "taimux" {
		t.Fatalf("unexpected default socket: %s", cfg.Tmux.Socket)
	}
	if cfg.Sandbox.Enabled {
		t.Fatalf("expected sandbox disabled by default")
	}
	if cfg.Sandbox.Driver != "auto" || !cfg.Sandbox.AllowNetwork {
		t.Fatalf("unexpected default sandbox: %+v", cfg.Sandbox)
	}
	if !cfg.Screenshot.ShowCursor || cfg.Screenshot.Ruler {
		t.Fatalf("unexpected default screenshot: %+v", cfg.Screenshot)
	}
	if cfg.Recording.Enabled || cfg.Recording.OutputDir != ".taimux/recordings" || cfg.Recording.IntervalMs != 100 {
		t.Fatalf("unexpected default recording config: %+v", cfg.Recording)
	}
}

func TestHierarchicalConfigMergeAndOverrides(t *testing.T) {
	tmp := t.TempDir()

	// 1. Global config in XDG_CONFIG_HOME/taimux/config.yaml
	xdgDir := filepath.Join(tmp, "xdg")
	globalCfgDir := filepath.Join(xdgDir, "taimux")
	if err := os.MkdirAll(globalCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	globalYAML := `
viewport:
  cols: 80
  rows: 24
sandbox:
  enabled: true
  driver: bwrap
  allow_network: false
screenshot:
  theme: monokai
  ruler: true
`
	if err := os.WriteFile(filepath.Join(globalCfgDir, "config.yaml"), []byte(globalYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Project config in parent directory (.taimux.yaml) searched from child subdirectory
	projRoot := filepath.Join(tmp, "workspace", "myproj")
	subDir := filepath.Join(projRoot, "cmd", "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	projectYAML := `
viewport:
  cols: 140
sandbox:
  driver: seatbelt
  writable_paths:
    - "."
    - "/var/tmp"
screenshot:
  font: "FiraCode Nerd Font Mono"
recording:
  enabled: true
  interval_ms: 150
`
	if err := os.WriteFile(filepath.Join(projRoot, ".taimux.yaml"), []byte(projectYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CONFIG_HOME", xdgDir)

	// Load without CLI overrides
	cfg, err := Load(subDir, nil)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	// Project overrode cols (140), global set rows (24)
	if cfg.Viewport.Cols != 140 {
		t.Errorf("expected cols=140 from project config, got %d", cfg.Viewport.Cols)
	}
	if cfg.Viewport.Rows != 24 {
		t.Errorf("expected rows=24 from global config, got %d", cfg.Viewport.Rows)
	}
	// Global enabled sandbox and disabled network; project changed driver to seatbelt
	if !cfg.Sandbox.Enabled {
		t.Errorf("expected sandbox.enabled=true from global config")
	}
	if cfg.Sandbox.Driver != "seatbelt" {
		t.Errorf("expected sandbox.driver=seatbelt from project config, got %s", cfg.Sandbox.Driver)
	}
	if cfg.Sandbox.AllowNetwork {
		t.Errorf("expected sandbox.allow_network=false from global config")
	}
	if len(cfg.Sandbox.WritablePaths) != 2 || cfg.Sandbox.WritablePaths[1] != "/var/tmp" {
		t.Errorf("unexpected writable_paths: %+v", cfg.Sandbox.WritablePaths)
	}
	// Screenshot merged both global and project settings
	if cfg.Screenshot.Theme != "monokai" || !cfg.Screenshot.Ruler {
		t.Errorf("unexpected screenshot global settings: %+v", cfg.Screenshot)
	}
	if cfg.Screenshot.Font != "FiraCode Nerd Font Mono" {
		t.Errorf("unexpected screenshot font: %s", cfg.Screenshot.Font)
	}
	if !cfg.Recording.Enabled || cfg.Recording.IntervalMs != 150 || cfg.Recording.OutputDir != ".taimux/recordings" {
		t.Errorf("unexpected merged recording config: %+v", cfg.Recording)
	}

	// 3. Apply CLI flag overrides
	overrideCols := 160
	overrideRuler := false
	overrideRecDir := "/tmp/custom-rec"
	cfgWithOverrides, err := Load(subDir, &Overrides{
		Cols:         &overrideCols,
		Ruler:        &overrideRuler,
		RecordingDir: &overrideRecDir,
	})
	if err != nil {
		t.Fatalf("Load with overrides failed: %v", err)
	}
	if cfgWithOverrides.Viewport.Cols != 160 {
		t.Errorf("expected CLI override cols=160, got %d", cfgWithOverrides.Viewport.Cols)
	}
	if cfgWithOverrides.Screenshot.Ruler {
		t.Errorf("expected CLI override ruler=false, got true")
	}
	if cfgWithOverrides.Recording.OutputDir != "/tmp/custom-rec" {
		t.Errorf("expected CLI override recording.output_dir=/tmp/custom-rec, got %s", cfgWithOverrides.Recording.OutputDir)
	}
}

func TestContainmentConfigDefaultsAndPrecedence(t *testing.T) {
	def := Default()
	if def.Sandbox.Containment != "native" {
		t.Fatalf("expected default containment=native, got %q", def.Sandbox.Containment)
	}
	if def.Sandbox.Engine != "auto" {
		t.Fatalf("expected default engine=auto, got %q", def.Sandbox.Engine)
	}

	tmpDir := t.TempDir()
	globalPath := filepath.Join(tmpDir, "global.yaml")
	if err := os.WriteFile(globalPath, []byte("sandbox:\n  enabled: true\n  containment: full\n  engine: podman\n  image: ghcr.io/example/global:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	projectDir := filepath.Join(tmpDir, "proj")
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, ".taimux.yaml"), []byte("sandbox:\n  containment: native\n  engine: docker\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadFromPaths(globalPath, projectDir, nil)
	if err != nil {
		t.Fatalf("LoadFromPaths failed: %v", err)
	}
	if cfg.Sandbox.Containment != "native" || cfg.Sandbox.Engine != "docker" || cfg.Sandbox.Image != "ghcr.io/example/global:latest" {
		t.Fatalf("unexpected merged containment config: %+v", cfg.Sandbox)
	}

	cliMode := "full"
	cliEngine := "podman"
	cliImg := "localhost/taimux-test:v1"
	cfg, err = LoadFromPaths(globalPath, projectDir, &Overrides{
		SandboxContainment: &cliMode,
		SandboxEngine:      &cliEngine,
		SandboxImage:       &cliImg,
	})
	if err != nil {
		t.Fatalf("LoadFromPaths with overrides failed: %v", err)
	}
	if cfg.Sandbox.Containment != "full" || cfg.Sandbox.Engine != "podman" || cfg.Sandbox.Image != "localhost/taimux-test:v1" {
		t.Fatalf("CLI overrides did not take precedence: %+v", cfg.Sandbox)
	}

	badMode := "vm-magic"
	if _, err := LoadFromPaths("", projectDir, &Overrides{SandboxContainment: &badMode}); err == nil {
		t.Fatalf("expected error for invalid containment mode")
	}
	badEngine := "containerd"
	if _, err := LoadFromPaths("", projectDir, &Overrides{SandboxEngine: &badEngine}); err == nil {
		t.Fatalf("expected error for invalid sandbox engine")
	}
}
