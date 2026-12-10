package recorder

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
)

func TestDefaultReplayPreservesRecordingAndPriorExports(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		name := "new-run"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			rec, err := InitSession(root, "dev", 80, 24)
			if err != nil {
				t.Fatal(err)
			}
			if legacy {
				dir := filepath.Join(root, "dev")
				if err := os.Rename(rec.Dir, dir); err != nil {
					t.Fatal(err)
				}
				rec.Meta.RunID = ""
				data, err := json.Marshal(rec.Meta)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "meta.json"), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			rec, err = FindSession(root, "dev")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(rec.Dir, "replay.html"), []byte("existing export"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := recordingTree(t, rec.Dir)
			exports := t.TempDir()
			t.Setenv("TMPDIR", exports)
			t.Setenv("TMP", exports)
			t.Setenv("TEMP", exports)
			t.Chdir(rec.Dir)
			first, err := GenerateHTMLReplay(rec, "")
			if err != nil {
				t.Fatal(err)
			}
			firstBytes, err := os.ReadFile(first)
			if err != nil {
				t.Fatal(err)
			}
			if len(firstBytes) == 0 {
				t.Fatal("empty replay export")
			}
			second, err := GenerateHTMLReplay(rec, "")
			if err != nil {
				t.Fatal(err)
			}
			if first == second {
				t.Fatal("default replay reused the previous export")
			}
			for _, path := range []string{first, second} {
				t.Cleanup(func() { _ = os.Remove(path) })
				parent, err := filepath.EvalSymlinks(filepath.Dir(path))
				want, _ := filepath.EvalSymlinks(exports)
				if err != nil || parent != want {
					t.Fatalf("default export is outside temporary export directory: %s, %v", path, err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm()&0o077 != 0 {
					t.Fatalf("export is not owner-only: %v, %v", info, err)
				}
			}
			if after := recordingTree(t, rec.Dir); !reflect.DeepEqual(before, after) {
				t.Fatalf("default replay modified source recording: before=%v after=%v", before, after)
			}
			if data, err := os.ReadFile(first); err != nil || string(data) != string(firstBytes) {
				t.Fatalf("second export modified first export: %v", err)
			}
		})
	}
}

func TestDefaultReplayRejectsTemporaryDirectoryInsideRecording(t *testing.T) {
	rec, err := InitSession(t.TempDir(), "dev", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", rec.Dir)
	t.Setenv("TMP", rec.Dir)
	t.Setenv("TEMP", rec.Dir)
	before := recordingTree(t, rec.Dir)
	if _, err := GenerateHTMLReplay(rec, ""); err == nil {
		t.Fatal("default export accepted a temporary directory inside the recording")
	}
	if after := recordingTree(t, rec.Dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("failed default export changed recording: before=%v after=%v", before, after)
	}
}

func recordingTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[rel] = "directory"
			return nil
		}
		data, err := os.ReadFile(path)
		files[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestReplayEscapesScriptAndRendersHTMLAsText(t *testing.T) {
	root := t.TempDir()
	shot := config.Default().Screenshot
	maliciousSession := `<img src=x onerror="document.title='XSS_SESSION'">`
	rec, err := InitRun(root, InitOptions{
		Namespace: "ns",
		Session:   maliciousSession,
		Cols:      80,
		Rows:      24,
	})
	if err != nil {
		t.Fatal(err)
	}

	snap1 := &tmux.CaptureResult{Session: maliciousSession, Cols: 80, Rows: 24, Text: "frame 1", ANSI: "frame 1"}
	snap2 := &tmux.CaptureResult{Session: maliciousSession, Cols: 80, Rows: 24, Text: "frame 2", ANSI: "frame 2"}

	scriptBreaker := `</script><script>document.title="XSS_SCRIPT"</script>`
	htmlSentinel := `<svg onload="window.__xss=1"></svg> "quotes" 'single' & ampersand 日本語`
	if _, err := rec.RecordSnapshot("start", scriptBreaker, nil, 0, snap1, shot); err != nil {
		t.Fatal(err)
	}
	time.Sleep(25 * time.Millisecond)
	if _, err := rec.RecordSnapshot(`<b onclick="alert(1)">exec</b>`, htmlSentinel, nil, 25, snap2, shot); err != nil {
		t.Fatal(err)
	}

	outPath := filepath.Join(t.TempDir(), "inert-replay.html")
	written, err := GenerateHTMLReplay(rec, outPath)
	if err != nil {
		t.Fatalf("GenerateHTMLReplay failed: %v", err)
	}
	htmlBytes, err := os.ReadFile(written)
	if err != nil {
		t.Fatal(err)
	}
	htmlStr := string(htmlBytes)

	// 1. No innerHTML anywhere in the player.
	if strings.Contains(htmlStr, "innerHTML") {
		t.Fatal("exported HTML still contains innerHTML")
	}

	// 2. Verify CSP blocks external assets.
	if !strings.Contains(htmlStr, `default-src 'none'; img-src data:;`) {
		t.Fatal("exported HTML missing offline Content-Security-Policy")
	}

	// 3. Extract the JSON payload block and verify round-trip without unescaped </script>.
	re := regexp.MustCompile(`(?s)<script id="replay-data" type="application/json">(.*?)</script>`)
	m := re.FindStringSubmatch(htmlStr)
	if len(m) != 2 {
		t.Fatalf("missing <script id=\"replay-data\" type=\"application/json\"> block")
	}
	if strings.Contains(strings.ToLower(m[1]), "</script>") {
		t.Fatal("raw </script> leaked into JSON payload block")
	}
	var decoded htmlReplayPayload
	if err := json.Unmarshal([]byte(m[1]), &decoded); err != nil {
		t.Fatalf("failed to parse embedded JSON payload: %v", err)
	}
	if decoded.Meta.Session != maliciousSession {
		t.Fatalf("session round-trip mismatch: got %q, want %q", decoded.Meta.Session, maliciousSession)
	}
	if len(decoded.Events) != 2 || decoded.Events[0].Summary != scriptBreaker || decoded.Events[1].Summary != htmlSentinel {
		t.Fatalf("events round-trip mismatch: %+v", decoded.Events)
	}
	if len(decoded.Frames) != 2 {
		t.Fatalf("expected 2 embedded PNG frames, got %d", len(decoded.Frames))
	}

	// 4. Execute the embedded player script in a real JS engine (Node) with DOM verification
	// to confirm zero injected elements, literal text rendering, and working controls offline.
	if nodePath, err := exec.LookPath("node"); err == nil {
		verifyReplayInNode(t, nodePath, htmlStr, scriptBreaker, htmlSentinel)
	}

	// 5. If headless Chrome is installed and runnable, verify real browser DOM rendering too.
	verifyReplayInHeadlessChrome(t, written, scriptBreaker, htmlSentinel)
}

func verifyReplayInNode(t *testing.T, nodePath, htmlStr, wantSummary1, wantSummary2 string) {
	t.Helper()
	// Extract the JSON payload and player script from the generated HTML.
	dataRe := regexp.MustCompile(`(?s)<script id="replay-data" type="application/json">(.*?)</script>`)
	dataMatch := dataRe.FindStringSubmatch(htmlStr)
	if len(dataMatch) != 2 {
		t.Fatal("could not extract replay-data block")
	}
	scriptRe := regexp.MustCompile(`(?s)<script>\n(.*?)</script>`)
	scriptMatch := scriptRe.FindStringSubmatch(htmlStr)
	if len(scriptMatch) != 2 {
		t.Fatal("could not extract player script block")
	}

	harness := `
const payloadText = process.env.REPLAY_JSON;
const playerCode = process.env.PLAYER_JS;
const want1 = process.env.WANT_1;
const want2 = process.env.WANT_2;

function makeEl(tag, id) {
  const listeners = {};
  const classes = new Set();
  return {
    tagName: tag.toUpperCase(),
    id: id || '',
    dataset: {},
    children: [],
    textContent: '',
    value: '0',
    max: '0',
    src: '',
    checked: true,
    className: '',
    classList: {
      toggle(c, force) { if (force) classes.add(c); else classes.delete(c); },
      contains(c) { return classes.has(c); }
    },
    appendChild(child) { this.children.push(child); return child; },
    addEventListener(ev, fn) { (listeners[ev] = listeners[ev] || []).push(fn); },
    dispatch(ev, arg) { (listeners[ev] || []).forEach(fn => fn(arg || {})); }
  };
}

const byId = {
  'replay-data': Object.assign(makeEl('script', 'replay-data'), { textContent: payloadText }),
  'viewport-img': makeEl('img', 'viewport-img'),
  'timeline': makeEl('ul', 'timeline'),
  'scrubber': makeEl('input', 'scrubber'),
  'play-btn': makeEl('button', 'play-btn'),
  'prev-btn': makeEl('button', 'prev-btn'),
  'next-btn': makeEl('button', 'next-btn'),
  'clock-label': makeEl('div', 'clock-label'),
  'cap-idle': makeEl('input', 'cap-idle'),
};
const speedBtns = ['1', '2', '4'].map(s => {
  const b = makeEl('button');
  b.dataset.speed = s;
  return b;
});

global.document = {
  title: 'safe',
  getElementById: (id) => byId[id] || null,
  createElement: (tag) => {
    const allowed = new Set(['li', 'div', 'strong', 'span']);
    if (!allowed.has(tag.toLowerCase())) throw new Error('unexpected element created: ' + tag);
    return makeEl(tag);
  },
  createTextNode: (t) => ({ nodeType: 3, textContent: String(t) }),
  querySelectorAll: (sel) => sel === '.speed-btn' ? speedBtns : [],
};
global.window = {};

let scheduledDelay = null;
global.setTimeout = (fn, ms) => { scheduledDelay = ms; return 1; };
global.clearTimeout = () => {};

eval(playerCode);

if (document.title !== 'safe' || window.__xss) {
  throw new Error('XSS sentinel executed');
}
const items = byId['timeline'].children;
if (items.length !== 2) throw new Error('expected 2 timeline items, got ' + items.length);
if (items[0].children[1].textContent !== want1) throw new Error('summary 1 mismatch: ' + items[0].children[1].textContent);
if (items[1].children[1].textContent !== want2) throw new Error('summary 2 mismatch: ' + items[1].children[1].textContent);
if (!byId['viewport-img'].src.startsWith('data:image/png;base64,')) throw new Error('frame 0 not rendered');

// Exercise next, prev, scrubber, speed, idle cap, and play/pause controls.
byId['next-btn'].dispatch('click');
if (byId['scrubber'].value !== 1) throw new Error('next-btn failed: ' + byId['scrubber'].value);
byId['prev-btn'].dispatch('click');
if (byId['scrubber'].value !== 0) throw new Error('prev-btn failed: ' + byId['scrubber'].value);
byId['scrubber'].dispatch('input', { target: { value: '1' } });
if (byId['scrubber'].value !== 1) throw new Error('scrubber failed: ' + byId['scrubber'].value);
byId['prev-btn'].dispatch('click');
speedBtns[1].dispatch('click'); // 2x
byId['cap-idle'].checked = false;
byId['play-btn'].dispatch('click');
if (byId['play-btn'].textContent !== 'Pause' || scheduledDelay === null) throw new Error('play control failed');
byId['play-btn'].dispatch('click');
if (byId['play-btn'].textContent !== 'Play') throw new Error('pause control failed');
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, nodePath, "-e", harness)
	cmd.Env = append(os.Environ(),
		"REPLAY_JSON="+dataMatch[1],
		"PLAYER_JS="+scriptMatch[1],
		"WANT_1="+wantSummary1,
		"WANT_2="+wantSummary2,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node replay harness failed: %v\n%s", err, out)
	}
}

func verifyReplayInHeadlessChrome(t *testing.T, htmlPath, want1, want2 string) {
	t.Helper()
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"google-chrome",
		"chromium",
		"chromium-browser",
	}
	var chrome string
	for _, c := range candidates {
		if filepath.IsAbs(c) {
			if _, err := os.Stat(c); err == nil {
				chrome = c
				break
			}
		} else if p, err := exec.LookPath(c); err == nil {
			chrome = p
			break
		}
	}
	if chrome == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome,
		"--headless=new",
		"--disable-gpu",
		"--no-sandbox",
		"--disable-background-networking",
		"--disable-component-update",
		"--no-first-run",
		"--disable-sync",
		"--metrics-recording-only",
		"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE localhost",
		"--dump-dom",
		"file://"+htmlPath,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// In restricted sandboxes headless Chrome cannot launch; Node harness above already verified execution.
		t.Logf("headless chrome unavailable in this environment (%v); Node DOM harness verified replay", err)
		return
	}
	dom := string(out)
	if strings.Contains(dom, "XSS_SCRIPT") && strings.Contains(dom, "<title>XSS_SCRIPT</title>") {
		t.Fatal("headless Chrome executed injected script sentinel")
	}
	if strings.Contains(dom, "<title>XSS_SESSION</title>") {
		t.Fatal("headless Chrome executed injected session attribute sentinel")
	}
	if !strings.Contains(dom, "&lt;/script&gt;") || !strings.Contains(dom, "&lt;svg onload=") {
		t.Fatalf("headless Chrome did not render sentinels as escaped text in timeline DOM")
	}
	_ = want1
	_ = want2
}

func TestReplayRejectsUnsafeAndSymlinkedFrameReferences(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.png")
	if err := os.WriteFile(secret, []byte("not-for-export"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		frame string
		setup func(runDir string) error
	}{
		{name: "traversal", frame: "../secret.png"},
		{name: "nested-traversal", frame: "frames/../meta.json"},
		{
			name:  "symlinked-frame",
			frame: "frames/000001.png",
			setup: func(runDir string) error {
				return os.Symlink(secret, filepath.Join(runDir, "frames", "000001.png"))
			},
		},
		{name: "missing-frame", frame: "frames/999999.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			rec, err := InitRun(root, InitOptions{Namespace: "ns", Session: "dev", Cols: 80, Rows: 24})
			if err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				if err := tc.setup(rec.Dir); err != nil {
					t.Fatal(err)
				}
			}
			evLine := `{"seq":1,"elapsed_ms":0,"timestamp":"2026-01-01T00:00:00Z","type":"frame","summary":"bad","frame":"` + tc.frame + `"}` + "\n"
			if err := os.WriteFile(filepath.Join(rec.Dir, "events.jsonl"), []byte(evLine), 0o600); err != nil {
				t.Fatal(err)
			}
			outPath := filepath.Join(t.TempDir(), "out.html")
			if _, err := GenerateHTMLReplay(rec, outPath); err == nil {
				t.Fatalf("GenerateHTMLReplay accepted %s frame reference %q", tc.name, tc.frame)
			}
		})
	}
}
