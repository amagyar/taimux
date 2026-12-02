package sandbox

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ImageProbeResult holds the immutable image identity and verified Linux tools
// discovered inside a full-containment OCI image.
type ImageProbeResult struct {
	ImageRef     string
	ImageID      string
	TmuxPath     string
	TmuxVersion  string
	DefaultShell string
}

var imageTmuxVersionRe = regexp.MustCompile(`(\d+)\.(\d+)`)

// isHostOnlyExecutablePath reports whether execPath is clearly a macOS/host-specific
// path that cannot exist inside a standard Linux container image.
func isHostOnlyExecutablePath(execPath string) bool {
	p := strings.TrimSpace(execPath)
	if p == "" {
		return false
	}
	for _, prefix := range []string{"/opt/homebrew/", "/Applications/", "/Users/", "/System/", "/Library/", "/private/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// ResolveAndProbeImage resolves imageRef to its immutable image ID and verifies
// tmux (>= 3.2), the image's default shell, and any requested command inside an
// isolated, network-disabled ephemeral container.
func ResolveAndProbeImage(ctx context.Context, adapter *EngineAdapter, imageRef string, requestedCmd []string) (ImageProbeResult, error) {
	imageRef = strings.TrimSpace(imageRef)
	if imageRef == "" {
		return ImageProbeResult{}, fmt.Errorf("full containment requires a configured Linux OCI image (sandbox.image or sandbox.docker_image)")
	}

	reqExec := ""
	if len(requestedCmd) > 0 {
		reqExec = strings.TrimSpace(requestedCmd[0])
		if isHostOnlyExecutablePath(reqExec) {
			return ImageProbeResult{}, fmt.Errorf("requested executable %q is a host-only path and cannot run inside Linux image %q; omit the command to use the image's default shell or pass a Linux executable", reqExec, imageRef)
		}
	}

	inspectCtx, cancelInspect := context.WithTimeout(ctx, 10*time.Second)
	defer cancelInspect()
	idOut, idErr, err := adapter.Run(inspectCtx, "image", "inspect", "--format", "{{.Id}}", imageRef)
	if err != nil {
		return ImageProbeResult{}, fmt.Errorf("full-containment image %q is not available locally (%s); build it with `%s build -t %s -f containers/Containerfile containers` or pull a Linux image with tmux >= 3.2", imageRef, strings.TrimSpace(idErr), adapter.Engine, imageRef)
	}
	imageID := strings.TrimSpace(idOut)
	if imageID == "" {
		return ImageProbeResult{}, fmt.Errorf("failed to resolve immutable image ID for %q", imageRef)
	}

	probeScript := `
set -eu
TMUX_BIN="$(command -v tmux || true)"
if [ -z "$TMUX_BIN" ]; then
  echo "MISSING_TMUX=1" >&2
  exit 10
fi
TMUX_VER="$(tmux -V || true)"
DEF_SHELL=""
for s in /bin/bash /usr/bin/bash /bin/sh; do
  if [ -x "$s" ]; then
    DEF_SHELL="$s"
    break
  fi
done
if [ -z "$DEF_SHELL" ]; then
  echo "MISSING_SHELL=1" >&2
  exit 11
fi
if [ -n "${1:-}" ]; then
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "MISSING_CMD=$1" >&2
    exit 12
  fi
fi
printf 'TMUX_BIN=%s\nTMUX_VER=%s\nDEFAULT_SHELL=%s\n' "$TMUX_BIN" "$TMUX_VER" "$DEF_SHELL"
`
	probeCtx, cancelProbe := context.WithTimeout(ctx, 20*time.Second)
	defer cancelProbe()

	stdout, stderr, err := adapter.Run(probeCtx,
		"run", "--rm",
		"--network", "none",
		"--read-only",
		"--cap-drop=ALL",
		"--security-opt", "no-new-privileges",
		"--entrypoint", "/bin/sh",
		imageID,
		"-c", probeScript,
		"taimux-probe",
		reqExec,
	)
	if err != nil {
		errText := strings.TrimSpace(stderr)
		if strings.Contains(errText, "MISSING_TMUX=1") {
			return ImageProbeResult{}, fmt.Errorf("image %q (%s) does not contain tmux; build a Linux image with tmux >= 3.2 (see containers/Containerfile)", imageRef, imageID)
		}
		if strings.Contains(errText, "MISSING_SHELL=1") {
			return ImageProbeResult{}, fmt.Errorf("image %q (%s) does not contain a usable POSIX shell (/bin/bash or /bin/sh)", imageRef, imageID)
		}
		if strings.Contains(errText, "MISSING_CMD=") {
			hostHint := ""
			if runtime.GOOS == "darwin" && reqExec != "" {
				if _, statErr := os.Stat(reqExec); statErr == nil {
					hostHint = " (this executable exists on the macOS host but not in the Linux container image)"
				}
			}
			return ImageProbeResult{}, fmt.Errorf("requested command %q is not available inside Linux image %q%s", reqExec, imageRef, hostHint)
		}
		return ImageProbeResult{}, fmt.Errorf("prerequisite probe failed for image %q (%s): %w (%s)", imageRef, imageID, err, errText)
	}

	res := ImageProbeResult{
		ImageRef: imageRef,
		ImageID:  imageID,
	}
	for _, line := range strings.Split(stdout, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "TMUX_BIN":
			res.TmuxPath = v
		case "TMUX_VER":
			res.TmuxVersion = v
		case "DEFAULT_SHELL":
			res.DefaultShell = v
		}
	}
	if res.TmuxPath == "" || res.DefaultShell == "" {
		return ImageProbeResult{}, fmt.Errorf("image %q prerequisite probe returned incomplete tool metadata", imageRef)
	}
	if err := checkImageTmuxVersion(res.TmuxVersion); err != nil {
		return ImageProbeResult{}, fmt.Errorf("image %q tmux check failed: %w", imageRef, err)
	}
	return res, nil
}

func checkImageTmuxVersion(verStr string) error {
	m := imageTmuxVersionRe.FindStringSubmatch(verStr)
	if len(m) < 3 {
		return fmt.Errorf("unable to parse tmux version from %q (requires >= 3.2)", verStr)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 3 || (major == 3 && minor < 2) {
		return fmt.Errorf("unsupported tmux version %q: taimux requires tmux >= 3.2", verStr)
	}
	return nil
}
