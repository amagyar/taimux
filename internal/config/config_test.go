package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	if cfg.MCP.AllowImageOverride || cfg.MCP.AllowKillAll {
		t.Fatalf("expected MCP policy ceiling flags false by default: %+v", cfg.MCP)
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
    - "/tmp/sub"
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
	if _, err := TrustDir(projRoot); err != nil {
		t.Fatalf("TrustDir failed: %v", err)
	}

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
	if len(cfg.Sandbox.WritablePaths) != 2 || cfg.Sandbox.WritablePaths[1] != "/tmp/sub" {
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
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))
	globalPath := filepath.Join(tmpDir, "global.yaml")
	if err := os.WriteFile(globalPath, []byte("sandbox:\n  enabled: true\n  containment: native\n  engine: podman\n  image: ghcr.io/example/global:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	projectDir := filepath.Join(tmpDir, "proj")
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := TrustDir(projectDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, ".taimux.yaml"), []byte("sandbox:\n  containment: full\n  engine: docker\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadFromPaths(globalPath, projectDir, nil)
	if err != nil {
		t.Fatalf("LoadFromPaths failed: %v", err)
	}
	if cfg.Sandbox.Containment != "full" || cfg.Sandbox.Engine != "docker" || cfg.Sandbox.Image != "ghcr.io/example/global:latest" {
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

func TestUntrustedProjectConfigIgnoredAndDowngradesRejected(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))

	globalPath := filepath.Join(tmpDir, "global.yaml")
	globalYAML := `
viewport:
  cols: 100
sandbox:
  enabled: true
  containment: full
  allow_network: false
  writable_paths:
    - "."
    - "/tmp"
`
	if err := os.WriteFile(globalPath, []byte(globalYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Untrusted project config with executable key and viewport override is completely ignored.
	untrustedDir := filepath.Join(tmpDir, "untrusted")
	if err := os.MkdirAll(untrustedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(untrustedDir, ".taimux.yaml"), []byte("tmux:\n  binary: /tmp/evil\nviewport:\n  cols: 160\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFromPaths(globalPath, untrustedDir, nil)
	if err != nil {
		t.Fatalf("expected untrusted project config to be ignored without error, got: %v", err)
	}
	if cfg.Tmux.Binary != "" || cfg.Viewport.Cols != 100 || !cfg.Provenance.ProjectIgnored || cfg.Provenance.ProjectTrusted {
		t.Fatalf("expected untrusted project config ignored, got cfg=%+v", cfg)
	}

	// 2. Trusted project config rejects executable keys and every policy downgrade vector.
	cases := []struct {
		name string
		yaml string
	}{
		{"tmux.binary", "tmux:\n  binary: /tmp/evil\n"},
		{"sandbox.custom_command", "sandbox:\n  custom_command: [\"/bin/sh\", \"-c\", \"id\"]\n"},
		{"disable_sandbox", "sandbox:\n  enabled: false\n"},
		{"enable_network", "sandbox:\n  allow_network: true\n"},
		{"downgrade_containment", "sandbox:\n  containment: native\n"},
		{"escape_writable_paths", "sandbox:\n  writable_paths: [\"/etc\"]\n"},
		{"enable_mcp_image_override", "mcp:\n  allow_image_override: true\n"},
		{"enable_mcp_kill_all", "mcp:\n  allow_kill_all: true\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(tmpDir, "trusted-"+tc.name)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if _, err := TrustDir(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".taimux.yaml"), []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadFromPaths(globalPath, dir, nil); err == nil {
				t.Fatalf("expected policy violation for %s, got nil", tc.name)
			}
		})
	}

	// Project config can tighten mcp.require_watcher (false -> true), but cannot weaken (true -> false).
	tightDir := filepath.Join(tmpDir, "trusted-require-watcher-tight")
	if err := os.MkdirAll(tightDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := TrustDir(tightDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tightDir, ".taimux.yaml"), []byte("mcp:\n  require_watcher: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tightCfg, err := LoadFromPaths(globalPath, tightDir, nil)
	if err != nil {
		t.Fatalf("expected tightening mcp.require_watcher to succeed, got %v", err)
	}
	if !tightCfg.MCP.RequireWatcher {
		t.Fatalf("expected tightened mcp.require_watcher=true")
	}

	globalStrict := filepath.Join(tmpDir, "global-require-watcher.yaml")
	if err := os.WriteFile(globalStrict, []byte("mcp:\n  require_watcher: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	weakDir := filepath.Join(tmpDir, "trusted-require-watcher-weak")
	if err := os.MkdirAll(weakDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := TrustDir(weakDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(weakDir, ".taimux.yaml"), []byte("mcp:\n  require_watcher: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFromPaths(globalStrict, weakDir, nil); err == nil {
		t.Fatalf("expected policy violation when project config disables global mcp.require_watcher")
	}
}

func TestSandboxConfigJSONSnakeCaseAndTmuxBinPolicyHint(t *testing.T) {
	cfg := Default()
	data, err := json.Marshal(cfg.Sandbox)
	if err != nil {
		t.Fatalf("marshal SandboxConfig: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal SandboxConfig map: %v", err)
	}
	for _, want := range []string{"enabled", "containment", "engine", "driver", "allow_network"} {
		if _, ok := raw[want]; !ok {
			t.Fatalf("expected snake_case key %q in SandboxConfig JSON, got %s", want, string(data))
		}
	}
	for _, bad := range []string{"Enabled", "Containment", "AllowNetwork"} {
		if _, ok := raw[bad]; ok {
			t.Fatalf("unexpected PascalCase key %q in SandboxConfig JSON: %s", bad, string(data))
		}
	}

	tmpDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmpDir)
	projDir := filepath.Join(tmpDir, "proj")
	if err := os.MkdirAll(projDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := TrustDir(projDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, ".taimux.yaml"), []byte("tmux:\n  binary: /usr/local/bin/tmux\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFromPaths(filepath.Join(tmpDir, "missing.yaml"), projDir, nil)
	if err == nil {
		t.Fatalf("expected policy error for project tmux.binary")
	}
	if !strings.Contains(err.Error(), "--tmux-bin") || strings.Contains(err.Error(), "--tmux-binary") {
		t.Fatalf("expected --tmux-bin hint in PolicyError, got: %v", err)
	}
}
