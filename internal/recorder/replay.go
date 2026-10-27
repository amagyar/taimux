package recorder

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"
)

type htmlReplayPayload struct {
	Meta   SessionMeta       `json:"meta"`
	Events []Event           `json:"events"`
	Frames map[string]string `json:"frames"`
}

// GenerateHTMLReplay builds a self-contained HTML player at outputPath embedding the
// session's `events.jsonl` timeline and base64-encoded PNG frames with real-time
// `elapsed_ms` delta scheduling, `1x`/`2x`/`4x` speed controls, and idle-pause capping.
// An empty outputPath creates a unique owner-only file outside the recording.
func GenerateHTMLReplay(rec *Recorder, outputPath string) (string, error) {
	if rec == nil {
		return "", fmt.Errorf("recorder cannot be nil")
	}
	events, err := rec.ReadEvents()
	if err != nil {
		return "", fmt.Errorf("read recorded events: %w", err)
	}

	frames := make(map[string]string)
	for _, ev := range events {
		if ev.Frame == "" {
			continue
		}
		if _, exists := frames[ev.Frame]; exists {
			continue
		}
		frameFile := filepath.Join(rec.Dir, filepath.FromSlash(ev.Frame))
		data, err := os.ReadFile(frameFile)
		if err != nil {
			continue
		}
		frames[ev.Frame] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	}

	payload := htmlReplayPayload{
		Meta:   rec.Meta,
		Events: events,
		Frames: frames,
	}
	var jsonBuf bytes.Buffer
	enc := json.NewEncoder(&jsonBuf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return "", fmt.Errorf("encode replay payload: %w", err)
	}

	tmpl, err := template.New("replay").Parse(replayHTMLTemplate)
	if err != nil {
		return "", fmt.Errorf("parse replay template: %w", err)
	}

	var out bytes.Buffer
	err = tmpl.Execute(&out, struct {
		Session     string
		Cols        int
		Rows        int
		PayloadJSON template.JS
	}{
		Session:     rec.Meta.Session,
		Cols:        rec.Meta.Cols,
		Rows:        rec.Meta.Rows,
		PayloadJSON: template.JS(bytes.TrimSpace(jsonBuf.Bytes())),
	})
	if err != nil {
		return "", fmt.Errorf("render replay template: %w", err)
	}

	if outputPath == "" {
		return writeDefaultReplay(rec.Dir, out.Bytes())
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return "", fmt.Errorf("create output directory: %w", err)
	}
	if err := os.WriteFile(outputPath, out.Bytes(), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", outputPath, err)
	}
	return outputPath, nil
}

func writeDefaultReplay(recordingDir string, data []byte) (string, error) {
	outputDir, err := canonicalRoot(os.TempDir())
	if err != nil {
		return "", err
	}
	sourceDir, err := canonicalRoot(recordingDir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(sourceDir, outputDir)
	if err != nil {
		return "", err
	}
	if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("temporary export directory is inside the recording; specify an external --html path")
	}
	f, err := os.CreateTemp(outputDir, "taimux-replay-*.html")
	if err != nil {
		return "", fmt.Errorf("create replay export: %w", err)
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return "", fmt.Errorf("write replay export: %w", err)
	}
	if closeErr != nil {
		return "", fmt.Errorf("close replay export: %w", closeErr)
	}
	return f.Name(), nil
}

const replayHTMLTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8" />
<title>taimux Flight Replay — {{.Session}} ({{.Cols}}x{{.Rows}})</title>
<style>
  :root {
    --bg: #1e1f29;
    --panel: #282a36;
    --border: #44475a;
    --fg: #f8f8f2;
    --muted: #6272a4;
    --accent: #bd93f9;
    --green: #50fa7b;
    --red: #ff5555;
    --cyan: #8be9fd;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
    background: var(--bg);
    color: var(--fg);
    display: flex;
    flex-direction: column;
    height: 100vh;
  }
  header {
    padding: 10px 16px;
    background: var(--panel);
    border-bottom: 1px solid var(--border);
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .badge {
    background: var(--border);
    padding: 2px 8px;
    border-radius: 4px;
    font-size: 12px;
  }
  main {
    flex: 1;
    display: flex;
    overflow: hidden;
  }
  #stage {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 16px;
    overflow: auto;
  }
  #viewport-img {
    max-width: 100%;
    max-height: 100%;
    border: 1px solid var(--border);
    border-radius: 6px;
    box-shadow: 0 12px 32px rgba(0,0,0,0.45);
    image-rendering: crisp-edges;
  }
  aside {
    width: 360px;
    background: var(--panel);
    border-left: 1px solid var(--border);
    display: flex;
    flex-direction: column;
  }
  aside h3 {
    margin: 0;
    padding: 10px 14px;
    font-size: 13px;
    border-bottom: 1px solid var(--border);
    color: var(--cyan);
  }
  #timeline {
    flex: 1;
    overflow-y: auto;
    list-style: none;
    margin: 0;
    padding: 0;
  }
  #timeline li {
    padding: 8px 12px;
    border-bottom: 1px solid rgba(68,71,90,0.5);
    cursor: pointer;
    font-size: 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  #timeline li.active {
    background: rgba(189,147,249,0.2);
    border-left: 3px solid var(--accent);
  }
  footer {
    padding: 10px 16px;
    background: var(--panel);
    border-top: 1px solid var(--border);
    display: flex;
    align-items: center;
    gap: 12px;
  }
  button, select {
    background: var(--border);
    color: var(--fg);
    border: none;
    padding: 6px 12px;
    border-radius: 4px;
    cursor: pointer;
    font-family: inherit;
    font-size: 12px;
  }
  button.active-speed {
    background: var(--accent);
    color: #1e1f29;
    font-weight: bold;
  }
  #scrubber { flex: 1; }
</style>
</head>
<body>
<header>
  <div>
    <strong>TAIMUX FLIGHT RECORDER</strong>
    <span class="badge">{{.Session}} ({{.Cols}}x{{.Rows}})</span>
  </div>
  <div id="clock-label">0ms / 0ms</div>
</header>
<main>
  <div id="stage">
    <img id="viewport-img" alt="terminal frame" />
  </div>
  <aside>
    <h3>Action &amp; Frame Timeline</h3>
    <ul id="timeline"></ul>
  </aside>
</main>
<footer>
  <button id="play-btn">Play</button>
  <button id="prev-btn">&larr;</button>
  <button id="next-btn">&rarr;</button>
  <input type="range" id="scrubber" min="0" value="0" />
  <div>
    <button class="speed-btn active-speed" data-speed="1">1x</button>
    <button class="speed-btn" data-speed="2">2x</button>
    <button class="speed-btn" data-speed="4">4x</button>
  </div>
  <label style="font-size:12px;display:flex;align-items:center;gap:4px;">
    <input type="checkbox" id="cap-idle" checked /> Cap idle &gt;2s
  </label>
</footer>
<script>
const REPLAY_DATA = {{.PayloadJSON}};
const events = REPLAY_DATA.events || [];
const frames = REPLAY_DATA.frames || {};
const maxIdleGapMs = 2000;
let currentIndex = 0;
let playing = false;
let playbackSpeed = 1;
let timerId = null;

const imgEl = document.getElementById('viewport-img');
const timelineEl = document.getElementById('timeline');
const scrubberEl = document.getElementById('scrubber');
const playBtn = document.getElementById('play-btn');
const clockLabel = document.getElementById('clock-label');
const capIdleEl = document.getElementById('cap-idle');

scrubberEl.max = Math.max(0, events.length - 1);

events.forEach((ev, idx) => {
  const li = document.createElement('li');
  li.dataset.index = idx;
  const exitBadge = ev.exit_code !== undefined ? ' [exit=' + ev.exit_code + ']' : '';
  li.innerHTML = '<div><strong>#' + ev.seq + ' [' + ev.type + ']</strong> <span style="color:#8be9fd">+' + ev.elapsed_ms + 'ms</span>' + exitBadge + '</div>' +
                 '<div style="color:#f8f8f2;word-break:break-all;">' + (ev.summary || '') + '</div>';
  li.addEventListener('click', () => {
    pause();
    renderStep(idx);
  });
  timelineEl.appendChild(li);
});

function renderStep(idx) {
  if (!events.length) return;
  currentIndex = Math.max(0, Math.min(idx, events.length - 1));
  const cur = events[currentIndex];
  const totalMs = events[events.length - 1].elapsed_ms || 0;
  clockLabel.textContent = cur.elapsed_ms + 'ms / ' + totalMs + 'ms (step ' + (currentIndex + 1) + '/' + events.length + ')';
  scrubberEl.value = currentIndex;
  if (cur.frame && frames[cur.frame]) {
    imgEl.src = frames[cur.frame];
  }
  Array.from(timelineEl.children).forEach((el, i) => {
    el.classList.toggle('active', i === currentIndex);
  });
}

function scheduleNextStep() {
  if (!playing) return;
  if (currentIndex >= events.length - 1) {
    pause();
    return;
  }
  const cur = events[currentIndex];
  const next = events[currentIndex + 1];
  const rawDelta = Math.max(0, (next.elapsed_ms - cur.elapsed_ms));
  const effectiveDelta = capIdleEl.checked ? Math.min(rawDelta, maxIdleGapMs) : rawDelta;
  const delayMs = Math.max(16, Math.round(effectiveDelta / playbackSpeed));
  timerId = setTimeout(() => {
    renderStep(currentIndex + 1);
    scheduleNextStep();
  }, delayMs);
}

function play() {
  if (!events.length) return;
  if (currentIndex >= events.length - 1) {
    renderStep(0);
  }
  playing = true;
  playBtn.textContent = 'Pause';
  scheduleNextStep();
}

function pause() {
  playing = false;
  playBtn.textContent = 'Play';
  if (timerId) {
    clearTimeout(timerId);
    timerId = null;
  }
}

playBtn.addEventListener('click', () => playing ? pause() : play());
document.getElementById('prev-btn').addEventListener('click', () => { pause(); renderStep(currentIndex - 1); });
document.getElementById('next-btn').addEventListener('click', () => { pause(); renderStep(currentIndex + 1); });
scrubberEl.addEventListener('input', (e) => { pause(); renderStep(parseInt(e.target.value, 10)); });

document.querySelectorAll('.speed-btn').forEach((btn) => {
  btn.addEventListener('click', () => {
    playbackSpeed = parseFloat(btn.dataset.speed) || 1;
    document.querySelectorAll('.speed-btn').forEach((b) => b.classList.toggle('active-speed', b === btn));
    if (playing) {
      clearTimeout(timerId);
      scheduleNextStep();
    }
  });
});

renderStep(0);
</script>
</body>
</html>
`
