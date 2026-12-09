package main

import (
	"encoding/json"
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
			Permissions map[string]string `yaml:"permissions"`
			Steps       []struct {
				Name string         `yaml:"name"`
				Uses string         `yaml:"uses"`
				With map[string]any `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatalf("parse release.yml: %v", err)
	}
	for scope, level := range wf.Permissions {
		if level != "read" {
			t.Fatalf("release.yml top-level permissions must be read-only (got %s=%s)", scope, level)
		}
	}
	releaseJob, ok := wf.Jobs["release"]
	if !ok {
		t.Fatalf("expected release job in release.yml")
	}
	for _, wantScope := range []string{"contents", "id-token", "attestations"} {
		if releaseJob.Permissions[wantScope] != "write" {
			t.Fatalf("expected release job permissions.%s=write, got %+v", wantScope, releaseJob.Permissions)
		}
	}

	var (
		checkedOut    bool
		cosignIdx     = -1
		syftIdx       = -1
		goreleaserIdx = -1
		attestIdx     = -1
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
		case strings.HasPrefix(step.Uses, "actions/attest-build-provenance@"):
			attestIdx = i
		}
	}
	if !checkedOut {
		t.Fatalf("expected actions/checkout step in release.yml")
	}
	if cosignIdx < 0 || syftIdx < 0 || goreleaserIdx < 0 || attestIdx < 0 {
		t.Fatalf("expected cosign (%d), syft (%d), goreleaser (%d), and attest-build-provenance (%d) steps", cosignIdx, syftIdx, goreleaserIdx, attestIdx)
	}
	if cosignIdx > goreleaserIdx || syftIdx > goreleaserIdx {
		t.Fatalf("cosign (%d) and syft (%d) must be installed before goreleaser (%d)", cosignIdx, syftIdx, goreleaserIdx)
	}
	if attestIdx < goreleaserIdx {
		t.Fatalf("attest-build-provenance (%d) must run after goreleaser (%d)", attestIdx, goreleaserIdx)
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

func TestApacheLicenseConsistency(t *testing.T) {
	root := repoRootForReleaseTest(t)

	licenseBytes, err := os.ReadFile(filepath.Join(root, "LICENSE"))
	if err != nil {
		t.Fatalf("read LICENSE: %v", err)
	}
	licenseText := string(licenseBytes)
	if !strings.Contains(licenseText, "Apache License") || !strings.Contains(licenseText, "Version 2.0, January 2004") {
		t.Fatalf("expected root LICENSE to contain Apache License Version 2.0 text")
	}

	goreleaserBytes, err := os.ReadFile(filepath.Join(root, ".goreleaser.yaml"))
	if err != nil {
		t.Fatalf("read .goreleaser.yaml: %v", err)
	}
	var goreleaserCfg struct {
		Brews []struct {
			Name    string `yaml:"name"`
			License string `yaml:"license"`
		} `yaml:"brews"`
	}
	if err := yaml.Unmarshal(goreleaserBytes, &goreleaserCfg); err != nil {
		t.Fatalf("parse .goreleaser.yaml: %v", err)
	}
	if len(goreleaserCfg.Brews) == 0 {
		t.Fatalf("expected brews block in .goreleaser.yaml")
	}
	for _, brew := range goreleaserCfg.Brews {
		if brew.License != "Apache-2.0" {
			t.Fatalf("expected brew %q license=Apache-2.0, got %q", brew.Name, brew.License)
		}
	}

	manifests, err := filepath.Glob(filepath.Join(root, "npm", "*", "package.json"))
	if err != nil {
		t.Fatalf("glob npm manifests: %v", err)
	}
	if len(manifests) != 5 {
		t.Fatalf("expected 5 npm/*/package.json manifests, found %d: %v", len(manifests), manifests)
	}
	for _, manifest := range manifests {
		data, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatalf("read %s: %v", manifest, err)
		}
		var pkg struct {
			Name    string `json:"name"`
			License string `json:"license"`
		}
		if err := json.Unmarshal(data, &pkg); err != nil {
			t.Fatalf("parse %s: %v", manifest, err)
		}
		if pkg.License != "Apache-2.0" {
			t.Fatalf("expected %s (%s) license=Apache-2.0, got %q", manifest, pkg.Name, pkg.License)
		}
	}
}

func TestGovernanceAndSecurityDocs(t *testing.T) {
	root := repoRootForReleaseTest(t)

	for _, name := range []string{"SECURITY.md", "CONTRIBUTING.md", "CODE_OF_CONDUCT.md"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if len(strings.TrimSpace(string(data))) == 0 {
			t.Fatalf("expected %s to be non-empty", name)
		}
	}

	secBytes, err := os.ReadFile(filepath.Join(root, "SECURITY.md"))
	if err != nil {
		t.Fatalf("read SECURITY.md: %v", err)
	}
	secDoc := string(secBytes)
	for _, want := range []string{
		"docs/THREAT_MODEL.md",
		"security/advisories",
		"cosign verify-blob",
	} {
		if !strings.Contains(secDoc, want) {
			t.Fatalf("expected SECURITY.md to contain %q", want)
		}
	}

	readmeBytes, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	readme := string(readmeBytes)
	for _, want := range []string{
		"Apache_2.0",
		"api.scorecard.dev/projects/github.com/amagyar/taimux/badge",
		"bestpractices.dev/projects/17765/badge",
	} {
		if !strings.Contains(readme, want) {
			t.Fatalf("expected README.md badges to contain %q", want)
		}
	}
}

func TestAllWorkflowsSupplyChainHardening(t *testing.T) {
	root := repoRootForReleaseTest(t)
	workflows, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatalf("glob workflows: %v", err)
	}
	if len(workflows) < 4 {
		t.Fatalf("expected at least 4 workflows (security, release, scorecard, codeql), found %d: %v", len(workflows), workflows)
	}

	for _, wfPath := range workflows {
		wfName := filepath.Base(wfPath)
		data, err := os.ReadFile(wfPath)
		if err != nil {
			t.Fatalf("read %s: %v", wfName, err)
		}
		var wf struct {
			Permissions any `yaml:"permissions"`
			Jobs        map[string]struct {
				RunsOn      string `yaml:"runs-on"`
				Permissions any    `yaml:"permissions"`
				Strategy    struct {
					Matrix struct {
						OS []string `yaml:"os"`
					} `yaml:"matrix"`
				} `yaml:"strategy"`
				Steps []struct {
					Name string         `yaml:"name"`
					If   string         `yaml:"if"`
					Uses string         `yaml:"uses"`
					With map[string]any `yaml:"with"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(data, &wf); err != nil {
			t.Fatalf("parse %s: %v", wfName, err)
		}
		if wf.Permissions == nil {
			t.Fatalf("%s must declare top-level permissions", wfName)
		}
		if permStr, ok := wf.Permissions.(string); ok && permStr == "write-all" {
			t.Fatalf("%s must not use permissions: write-all", wfName)
		}
		if permMap, ok := wf.Permissions.(map[string]any); ok {
			for scope, level := range permMap {
				if levelStr, _ := level.(string); levelStr == "write" {
					t.Fatalf("%s must not declare top-level write permission (%s: write); scope write permissions to individual jobs", wfName, scope)
				}
			}
		}

		for jobName, job := range wf.Jobs {
			if len(job.Steps) == 0 {
				t.Fatalf("%s job %q has no steps", wfName, jobName)
			}
			for _, step := range job.Steps {
				if step.Uses == "" || strings.HasPrefix(step.Uses, "./") {
					continue
				}
				if !shaPinnedActionRE.MatchString(step.Uses) {
					t.Fatalf("%s job %q step %q uses unpinned action %q", wfName, jobName, step.Name, step.Uses)
				}
			}

			runsOnLinux := strings.Contains(job.RunsOn, "ubuntu") || slices.ContainsFunc(job.Strategy.Matrix.OS, func(s string) bool {
				return strings.Contains(s, "ubuntu")
			})
			if !runsOnLinux {
				continue
			}

			first := job.Steps[0]
			if !strings.HasPrefix(first.Uses, "step-security/harden-runner@") {
				t.Fatalf("%s job %q must run step-security/harden-runner as first step, got %q", wfName, jobName, first.Uses)
			}
			policy, _ := first.With["egress-policy"].(string)
			if policy != "block" {
				t.Fatalf("%s job %q harden-runner must set egress-policy to block, got %q", wfName, jobName, policy)
			}
			allowed, _ := first.With["allowed-endpoints"].(string)
			if strings.TrimSpace(allowed) == "" {
				t.Fatalf("%s job %q harden-runner must declare non-empty allowed-endpoints", wfName, jobName)
			}

			hasNonLinux := slices.ContainsFunc(job.Strategy.Matrix.OS, func(s string) bool {
				return !strings.Contains(s, "ubuntu")
			})
			if hasNonLinux && !strings.Contains(first.If, "runner.os == 'Linux'") {
				t.Fatalf("%s job %q runs on non-Linux matrix runners and must guard harden-runner with runner.os == 'Linux', got if=%q", wfName, jobName, first.If)
			}
		}
	}
}

func TestScorecardAndDependabotConfig(t *testing.T) {
	root := repoRootForReleaseTest(t)

	scBytes, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "scorecard.yml"))
	if err != nil {
		t.Fatalf("read scorecard.yml: %v", err)
	}
	var sc struct {
		Jobs map[string]struct {
			Permissions map[string]string `yaml:"permissions"`
			Steps       []struct {
				Uses string         `yaml:"uses"`
				With map[string]any `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(scBytes, &sc); err != nil {
		t.Fatalf("parse scorecard.yml: %v", err)
	}
	analysis, ok := sc.Jobs["analysis"]
	if !ok {
		t.Fatalf("expected analysis job in scorecard.yml")
	}
	if analysis.Permissions["security-events"] != "write" || analysis.Permissions["id-token"] != "write" || analysis.Permissions["contents"] != "read" {
		t.Fatalf("unexpected scorecard analysis permissions: %+v", analysis.Permissions)
	}

	var hasScorecard, hasUploadArtifact, hasUploadSARIF bool
	for _, step := range analysis.Steps {
		switch {
		case strings.HasPrefix(step.Uses, "ossf/scorecard-action@"):
			hasScorecard = true
			if pub, _ := step.With["publish_results"].(bool); !pub {
				t.Fatalf("expected ossf/scorecard-action publish_results=true, got %+v", step.With)
			}
			if fmtStr, _ := step.With["results_format"].(string); fmtStr != "sarif" {
				t.Fatalf("expected ossf/scorecard-action results_format=sarif, got %+v", step.With)
			}
		case strings.HasPrefix(step.Uses, "actions/upload-artifact@"):
			hasUploadArtifact = true
		case strings.HasPrefix(step.Uses, "github/codeql-action/upload-sarif@"):
			hasUploadSARIF = true
		}
	}
	if !hasScorecard || !hasUploadArtifact || !hasUploadSARIF {
		t.Fatalf("scorecard.yml missing required steps: scorecard=%v upload-artifact=%v upload-sarif=%v", hasScorecard, hasUploadArtifact, hasUploadSARIF)
	}

	depBytes, err := os.ReadFile(filepath.Join(root, ".github", "dependabot.yml"))
	if err != nil {
		t.Fatalf("read dependabot.yml: %v", err)
	}
	var dep struct {
		Version int `yaml:"version"`
		Updates []struct {
			Ecosystem string `yaml:"package-ecosystem"`
			Directory string `yaml:"directory"`
			Schedule  struct {
				Interval string `yaml:"interval"`
			} `yaml:"schedule"`
		} `yaml:"updates"`
	}
	if err := yaml.Unmarshal(depBytes, &dep); err != nil {
		t.Fatalf("parse dependabot.yml: %v", err)
	}
	if dep.Version != 2 {
		t.Fatalf("expected dependabot version 2, got %d", dep.Version)
	}
	found := map[string]bool{}
	for _, u := range dep.Updates {
		if u.Directory == "/" && u.Schedule.Interval != "" {
			found[u.Ecosystem] = true
		}
	}
	for _, eco := range []string{"gomod", "github-actions"} {
		if !found[eco] {
			t.Fatalf("expected dependabot.yml to configure %q updates at /", eco)
		}
	}
}

func TestCodeQLWorkflowConfig(t *testing.T) {
	root := repoRootForReleaseTest(t)
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "codeql.yml"))
	if err != nil {
		t.Fatalf("read codeql.yml: %v", err)
	}
	var wf struct {
		Jobs map[string]struct {
			Permissions map[string]string `yaml:"permissions"`
			Steps       []struct {
				Uses string         `yaml:"uses"`
				With map[string]any `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatalf("parse codeql.yml: %v", err)
	}
	job, ok := wf.Jobs["analyze"]
	if !ok {
		t.Fatalf("expected analyze job in codeql.yml")
	}
	if job.Permissions["security-events"] != "write" || job.Permissions["contents"] != "read" {
		t.Fatalf("unexpected codeql analyze permissions: %+v", job.Permissions)
	}
	var hasInitGo, hasAnalyze bool
	for _, step := range job.Steps {
		if strings.HasPrefix(step.Uses, "github/codeql-action/init@") {
			if lang, _ := step.With["languages"].(string); strings.Contains(lang, "go") {
				hasInitGo = true
			}
		}
		if strings.HasPrefix(step.Uses, "github/codeql-action/analyze@") {
			hasAnalyze = true
		}
	}
	if !hasInitGo || !hasAnalyze {
		t.Fatalf("codeql.yml missing required steps: init(go)=%v analyze=%v", hasInitGo, hasAnalyze)
	}
}
