package config

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzMergeTrustedProjectConfig(f *testing.F) {
	f.Add([]byte("sandbox:\n  enabled: false\n"))
	f.Add([]byte("sandbox:\n  allow_network: true\n  containment: native\n"))
	f.Add([]byte("tmux:\n  binary: /tmp/evil\nsandbox:\n  custom_command: [sh, -c, id]\n"))
	f.Add([]byte("mcp:\n  allow_image_override: true\n  allow_kill_all: true\n"))
	f.Add([]byte("defaults:\n  cols: 120\n  rows: 40\n"))
	f.Add([]byte(":::invalid-yaml:::\n\t\x00"))

	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, ".taimux.yaml")
		if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
			t.Fatal(err)
		}

		// Start from a hardened host policy ceiling and verify untrusted/trusted project YAML
		// can never panic or silently weaken monotonic host security guarantees.
		cfg := Default()
		cfg.Sandbox.Enabled = true
		cfg.Sandbox.AllowNetwork = false
		cfg.Sandbox.Containment = "full"
		cfg.Sandbox.WritablePaths = []string{"."}
		cfg.MCP.AllowImageOverride = false
		cfg.MCP.AllowKillAll = false

		if err := mergeTrustedProjectConfig(&cfg, cfgPath, dir); err == nil {
			if !cfg.Sandbox.Enabled {
				t.Fatal("project config weakened sandbox.enabled=true to false")
			}
			if cfg.Sandbox.AllowNetwork {
				t.Fatal("project config weakened sandbox.allow_network=false to true")
			}
			if cfg.Sandbox.Containment != "full" {
				t.Fatalf("project config weakened sandbox.containment=full to %q", cfg.Sandbox.Containment)
			}
			if cfg.MCP.AllowImageOverride || cfg.MCP.AllowKillAll {
				t.Fatal("project config enabled restricted MCP opt-in flags")
			}
		}
	})
}
