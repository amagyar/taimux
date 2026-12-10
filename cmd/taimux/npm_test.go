package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestNPMPackagesZeroLifecycleScriptsAndStaging(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	// 1. Verify all 5 package.json manifests contain zero install lifecycle scripts
	manifests := []string{
		filepath.Join(repoRoot, "npm", "taimux", "package.json"),
		filepath.Join(repoRoot, "npm", "cli-darwin-arm64", "package.json"),
		filepath.Join(repoRoot, "npm", "cli-darwin-x64", "package.json"),
		filepath.Join(repoRoot, "npm", "cli-linux-x64", "package.json"),
		filepath.Join(repoRoot, "npm", "cli-linux-arm64", "package.json"),
	}
	for _, mPath := range manifests {
		data, err := os.ReadFile(mPath)
		if err != nil {
			t.Fatalf("read manifest %s: %v", mPath, err)
		}
		var raw map[string]any
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatalf("parse manifest %s: %v", mPath, err)
		}
		if scripts, ok := raw["scripts"].(map[string]any); ok {
			for _, forbidden := range []string{"preinstall", "install", "postinstall"} {
				if _, has := scripts[forbidden]; has {
					t.Fatalf("manifest %s contains forbidden %q script", mPath, forbidden)
				}
			}
		}
		if strings.Contains(mPath, "cli-") {
			if _, hasOS := raw["os"]; !hasOS {
				t.Errorf("platform manifest %s missing \"os\" field", mPath)
			}
			if _, hasCPU := raw["cpu"]; !hasCPU {
				t.Errorf("platform manifest %s missing \"cpu\" field", mPath)
			}
		}
	}

	// 2. Test `node scripts/stage-npm.mjs` against a temporary copy of `npm/` and mock GoReleaser `dist/`
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found in $PATH; skipping stage-npm.mjs execution test")
	}

	tmp := t.TempDir()
	tmpNPM := filepath.Join(tmp, "npm")
	distDir := filepath.Join(tmp, "dist")

	// Copy npm manifests into tmpNPM
	for _, rel := range []string{
		"taimux/package.json",
		"taimux/bin/taimux.js",
		"cli-darwin-arm64/package.json",
		"cli-darwin-x64/package.json",
		"cli-linux-x64/package.json",
		"cli-linux-arm64/package.json",
	} {
		src := filepath.Join(repoRoot, "npm", filepath.FromSlash(rel))
		dst := filepath.Join(tmpNPM, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Build real taimux binary for current host and populate all 4 dist target dirs
	hostBin := filepath.Join(tmp, "taimux-host")
	buildCmd := exec.Command("go", "build", "-o", hostBin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v (%s)", err, string(out))
	}
	hostBytes, err := os.ReadFile(hostBin)
	if err != nil {
		t.Fatal(err)
	}

	for _, targetSub := range []string{
		"taimux_darwin_arm64_v8.0",
		"taimux_darwin_amd64_v1",
		"taimux_linux_amd64_v1",
		"taimux_linux_arm64_v8.0",
	} {
		targetFile := filepath.Join(distDir, targetSub, "taimux")
		if err := os.MkdirAll(filepath.Dir(targetFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(targetFile, hostBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	stageScript := filepath.Join(repoRoot, "scripts", "stage-npm.mjs")
	stageCmd := exec.Command(nodeBin, stageScript, "--version", "0.2.0", "--dist", distDir, "--npm-root", tmpNPM)
	if out, err := stageCmd.CombinedOutput(); err != nil {
		t.Fatalf("stage-npm.mjs failed: %v (%s)", err, string(out))
	}

	// Verify root package.json updated to 0.2.0
	rootUpdated, err := os.ReadFile(filepath.Join(tmpNPM, "taimux", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rootUpdated), `"version": "0.2.0"`) {
		t.Fatalf("expected root package.json version 0.2.0, got:\n%s", string(rootUpdated))
	}

	// Verify staged binary has 0755 permissions and `node bin/taimux.js doctor --format json` succeeds
	if (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && (runtime.GOARCH == "arm64" || runtime.GOARCH == "amd64") {
		launcher := filepath.Join(tmpNPM, "taimux", "bin", "taimux.js")
		runCmd := exec.Command(nodeBin, launcher, "doctor", "--format", "json")
		out, err := runCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("node taimux.js doctor --format json failed: %v (%s)", err, string(out))
		}
		if !strings.Contains(string(out), `"tmux_binary"`) {
			t.Fatalf("unexpected launcher output: %s", string(out))
		}
	}
}

func TestGoReleaserAndReleaseWorkflowConfig(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	goModBytes, err := os.ReadFile(filepath.Join(repoRoot, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	var modulePath string
	for _, line := range strings.Split(string(goModBytes), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			modulePath = fields[1]
			break
		}
	}
	if modulePath == "" {
		t.Fatal("go.mod missing module directive")
	}

	goreleaserBytes, err := os.ReadFile(filepath.Join(repoRoot, ".goreleaser.yaml"))
	if err != nil {
		t.Fatalf("read .goreleaser.yaml: %v", err)
	}
	var gr map[string]any
	if err := yaml.Unmarshal(goreleaserBytes, &gr); err != nil {
		t.Fatalf("invalid .goreleaser.yaml YAML: %v", err)
	}
	grStr := string(goreleaserBytes)
	for _, want := range []string{
		"CGO_ENABLED=0",
		"darwin",
		"linux",
		"amd64",
		"arm64",
		"-X " + modulePath + "/internal/version.Version=",
		"-X " + modulePath + "/internal/version.Commit=",
		"-X " + modulePath + "/internal/version.Date=",
		"brews:",
		"homebrew-tap",
	} {
		if !strings.Contains(grStr, want) {
			t.Errorf("expected .goreleaser.yaml to contain %q", want)
		}
	}

	workflowBytes, err := os.ReadFile(filepath.Join(repoRoot, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatalf("read .github/workflows/release.yml: %v", err)
	}
	var wf map[string]any
	if err := yaml.Unmarshal(workflowBytes, &wf); err != nil {
		t.Fatalf("invalid release.yml YAML: %v", err)
	}
	wfStr := string(workflowBytes)
	for _, want := range []string{
		"scripts/stage-npm.mjs",
		"cli-darwin-arm64",
		"cli-darwin-x64",
		"cli-linux-x64",
		"cli-linux-arm64",
		"npm publish ./npm/taimux",
	} {
		if !strings.Contains(wfStr, want) {
			t.Errorf("expected release.yml to contain %q", want)
		}
	}
}
