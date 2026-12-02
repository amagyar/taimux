package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestResolveAndProbeImageFixtures(t *testing.T) {
	// 1. Host-only macOS executable path is rejected immediately without running container.
	r := &fakeRunner{bins: map[string]string{"podman": "/opt/podman/bin/podman"}}
	adapter := NewEngineAdapter(EnginePodman, "/opt/podman/bin/podman", r)
	if _, err := ResolveAndProbeImage(context.Background(), adapter, "localhost/taimux-sandbox:latest", []string{"/opt/homebrew/bin/zsh"}); err == nil || !strings.Contains(err.Error(), "host-only path") {
		t.Fatalf("expected host-only path rejection, got %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("expected zero engine calls for host-only path rejection, got %d", len(r.calls))
	}

	// 2. Missing image returns actionable setup error.
	rMissing := &fakeRunner{
		runFunc: func(_ context.Context, _ string, args ...string) (string, string, error) {
			return "", "Error: image not known", errors.New("exit status 125")
		},
	}
	adapterMissing := NewEngineAdapter(EnginePodman, "/opt/podman/bin/podman", rMissing)
	if _, err := ResolveAndProbeImage(context.Background(), adapterMissing, "localhost/missing:latest", nil); err == nil || !strings.Contains(err.Error(), "not available locally") || !strings.Contains(err.Error(), "containers/Containerfile") {
		t.Fatalf("expected actionable missing image error, got %v", err)
	}

	// 3. Image missing tmux fails clearly.
	rNoTmux := &fakeRunner{
		runFunc: func(_ context.Context, _ string, args ...string) (string, string, error) {
			if len(args) > 0 && args[0] == "image" {
				return "sha256:111111111111", "", nil
			}
			return "", "MISSING_TMUX=1\n", errors.New("exit status 10")
		},
	}
	adapterNoTmux := NewEngineAdapter(EnginePodman, "/opt/podman/bin/podman", rNoTmux)
	if _, err := ResolveAndProbeImage(context.Background(), adapterNoTmux, "alpine:latest", nil); err == nil || !strings.Contains(err.Error(), "does not contain tmux") {
		t.Fatalf("expected missing tmux error, got %v", err)
	}

	// 4. Missing requested command fails clearly.
	rNoCmd := &fakeRunner{
		runFunc: func(_ context.Context, _ string, args ...string) (string, string, error) {
			if len(args) > 0 && args[0] == "image" {
				return "sha256:222222222222", "", nil
			}
			return "", "MISSING_CMD=/usr/local/bin/nonexistent\n", errors.New("exit status 12")
		},
	}
	adapterNoCmd := NewEngineAdapter(EnginePodman, "/opt/podman/bin/podman", rNoCmd)
	if _, err := ResolveAndProbeImage(context.Background(), adapterNoCmd, "localhost/taimux-sandbox:latest", []string{"/usr/local/bin/nonexistent"}); err == nil || !strings.Contains(err.Error(), "not available inside Linux image") {
		t.Fatalf("expected missing command error, got %v", err)
	}

	// 5. Healthy image resolves immutable ID, tmux >= 3.2, and default shell.
	rHealthy := &fakeRunner{
		runFunc: func(_ context.Context, _ string, args ...string) (string, string, error) {
			if len(args) > 0 && args[0] == "image" {
				return "sha256:abcdef123456\n", "", nil
			}
			// Verify probe runs against immutable imageID, not mutable tag.
			foundID := false
			for _, a := range args {
				if a == "sha256:abcdef123456" {
					foundID = true
				}
			}
			if !foundID {
				t.Errorf("probe did not use immutable image ID: %v", args)
			}
			return "TMUX_BIN=/usr/bin/tmux\nTMUX_VER=tmux 3.5a\nDEFAULT_SHELL=/bin/bash\n", "", nil
		},
	}
	adapterHealthy := NewEngineAdapter(EnginePodman, "/opt/podman/bin/podman", rHealthy)
	res, err := ResolveAndProbeImage(context.Background(), adapterHealthy, "localhost/taimux-sandbox:latest", []string{"python3"})
	if err != nil {
		t.Fatalf("expected healthy probe to succeed: %v", err)
	}
	if res.ImageID != "sha256:abcdef123456" || res.TmuxPath != "/usr/bin/tmux" || res.DefaultShell != "/bin/bash" {
		t.Fatalf("unexpected ImageProbeResult: %+v", res)
	}
}
