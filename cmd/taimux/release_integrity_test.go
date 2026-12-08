package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func repoRootForReleaseTest(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func TestGoReleaserSBOMAndCosignConfig(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRootForReleaseTest(t), ".goreleaser.yaml"))
	if err != nil {
		t.Fatalf("read .goreleaser.yaml: %v", err)
	}
	var cfg struct {
		Version  int `yaml:"version"`
		Checksum struct {
			NameTemplate string `yaml:"name_template"`
			Algorithm    string `yaml:"algorithm"`
		} `yaml:"checksum"`
		SBOMs []struct {
			ID        string   `yaml:"id"`
			Artifacts string   `yaml:"artifacts"`
			Cmd       string   `yaml:"cmd"`
			Documents []string `yaml:"documents"`
			Args      []string `yaml:"args"`
		} `yaml:"sboms"`
		Signs []struct {
			ID          string   `yaml:"id"`
			Cmd         string   `yaml:"cmd"`
			Artifacts   string   `yaml:"artifacts"`
			Signature   string   `yaml:"signature"`
			Certificate string   `yaml:"certificate"`
			Args        []string `yaml:"args"`
		} `yaml:"signs"`
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse .goreleaser.yaml: %v", err)
	}
	if cfg.Version != 2 {
		t.Fatalf("expected goreleaser version 2, got %d", cfg.Version)
	}
	if cfg.Checksum.NameTemplate != "checksums.txt" || cfg.Checksum.Algorithm != "sha256" {
		t.Fatalf("unexpected checksum config: %+v", cfg.Checksum)
	}

	if len(cfg.SBOMs) == 0 {
		t.Fatalf("expected sboms block in .goreleaser.yaml")
	}
	sbom := cfg.SBOMs[0]
	if sbom.Artifacts != "archive" {
		t.Fatalf("expected sboms[0].artifacts=archive, got %q", sbom.Artifacts)
	}
	if sbom.Cmd != "" && sbom.Cmd != "syft" {
		t.Fatalf("expected syft sbom cmd, got %q", sbom.Cmd)
	}

	if len(cfg.Signs) == 0 {
		t.Fatalf("expected signs block in .goreleaser.yaml")
	}
	sign := cfg.Signs[0]
	if sign.Cmd != "cosign" || sign.Artifacts != "checksum" {
		t.Fatalf("expected cosign checksum signing, got %+v", sign)
	}
	if sign.Signature != "${artifact}.sig" || sign.Certificate != "${artifact}.pem" {
		t.Fatalf("expected .sig and .pem outputs, got sig=%q cert=%q", sign.Signature, sign.Certificate)
	}
	for _, wantArg := range []string{"sign-blob", "--output-certificate=${certificate}", "--output-signature=${signature}", "${artifact}", "--yes"} {
		if !slices.Contains(sign.Args, wantArg) {
			t.Fatalf("expected cosign sign args to contain %q, got %v", wantArg, sign.Args)
		}
	}
}

var shaPinnedActionRE = regexp.MustCompile(`^[^@]+@[0-9a-f]{40}$`)

func TestReleaseWorkflowSupplyChainHardening(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRootForReleaseTest(t), ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatalf("read release.yml: %v", err)
	}
	var wf struct {
		Permissions map[string]string `yaml:"permissions"`
		Jobs        map[string]struct {
			Steps []struct {
				Name string         `yaml:"name"`
				Uses string         `yaml:"uses"`
				With map[string]any `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatalf("parse release.yml: %v", err)
	}
	if wf.Permissions["id-token"] != "write" {
		t.Fatalf("expected permissions.id-token=write for keyless cosign/npm provenance, got %+v", wf.Permissions)
	}
	releaseJob, ok := wf.Jobs["release"]
	if !ok {
		t.Fatalf("expected release job in release.yml")
	}

	var (
		checkedOut     bool
		cosignIdx      = -1
		syftIdx        = -1
		goreleaserIdx  = -1
	)
	for i, step := range releaseJob.Steps {
		if step.Uses == "" {
			continue
		}
		if !shaPinnedActionRE.MatchString(step.Uses) {
			t.Fatalf("step %q uses unpinned action %q (must pin to 40-char commit SHA)", step.Name, step.Uses)
		}
		switch {
		case strings.HasPrefix(step.Uses, "actions/checkout@"):
			checkedOut = true
			pc, hasPC := step.With["persist-credentials"]
			if !hasPC || pc != false {
				t.Fatalf("actions/checkout must set persist-credentials: false, got %+v", step.With)
			}
		case strings.HasPrefix(step.Uses, "sigstore/cosign-installer@"):
			cosignIdx = i
		case strings.HasPrefix(step.Uses, "anchore/sbom-action/download-syft@"):
			syftIdx = i
		case strings.HasPrefix(step.Uses, "goreleaser/goreleaser-action@"):
			goreleaserIdx = i
		}
	}
	if !checkedOut {
		t.Fatalf("expected actions/checkout step in release.yml")
	}
	if cosignIdx < 0 || syftIdx < 0 || goreleaserIdx < 0 {
		t.Fatalf("expected cosign (%d), syft (%d), and goreleaser (%d) steps", cosignIdx, syftIdx, goreleaserIdx)
	}
	if cosignIdx > goreleaserIdx || syftIdx > goreleaserIdx {
		t.Fatalf("cosign (%d) and syft (%d) must be installed before goreleaser (%d)", cosignIdx, syftIdx, goreleaserIdx)
	}
}

func TestReleaseVerificationDocsMatchConfig(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRootForReleaseTest(t), "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	doc := string(data)
	for _, want := range []string{
		"cosign verify-blob",
		"--certificate checksums.txt.pem",
		"--signature checksums.txt.sig",
		"shasum -a 256 -c checksums.txt",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("expected README.md release verification docs to contain %q", want)
		}
	}
}
