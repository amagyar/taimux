package recorder

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/render"
	"github.com/adev/taimux/internal/tmux"
)

// SessionMeta stores session metadata in `<output_dir>/<session>/meta.json`.
type SessionMeta struct {
	Session     string `json:"session"`
	Cols        int    `json:"cols"`
	Rows        int    `json:"rows"`
	StartedAt   string `json:"started_at"`
	StartUnixMs int64  `json:"start_unix_ms"`
}

// Event represents a single chronological entry in `events.jsonl`.
type Event struct {
	Seq        int    `json:"seq"`
	ElapsedMs  int64  `json:"elapsed_ms"`
	Timestamp  string `json:"timestamp"`
	Type       string `json:"type"`
	Summary    string `json:"summary"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	Frame      string `json:"frame,omitempty"`
	FramePath  string `json:"frame_path,omitempty"`
}

// Recorder manages the flight recording directory for a single taimux session.
type Recorder struct {
	Dir  string
	Meta SessionMeta
	mu   sync.Mutex
}

// ResolveSessionDir returns the recording directory path for a session name.
func ResolveSessionDir(baseDir, workDir, session string) string {
	out := strings.TrimSpace(baseDir)
	if out == "" {
		out = ".taimux/recordings"
	}
	if !filepath.IsAbs(out) && workDir != "" {
		out = filepath.Join(workDir, out)
	}
	return filepath.Join(out, session)
}

// InitSession creates (or resets) `<baseDir>/<session>/` with `meta.json`, `events.jsonl`, and `frames/`.
func InitSession(sessionDir string, session string, cols, rows int) (*Recorder, error) {
	if strings.TrimSpace(session) == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	if err := os.RemoveAll(sessionDir); err != nil {
		return nil, fmt.Errorf("clear existing recording dir %s: %w", sessionDir, err)
	}
	framesDir := filepath.Join(sessionDir, "frames")
	if err := os.MkdirAll(framesDir, 0o755); err != nil {
		return nil, fmt.Errorf("create recording frames dir %s: %w", framesDir, err)
	}

	now := time.Now().UTC()
	meta := SessionMeta{
		Session:     session,
		Cols:        cols,
		Rows:        rows,
		StartedAt:   now.Format(time.RFC3339Nano),
		StartUnixMs: now.UnixMilli(),
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(sessionDir, "meta.json"), metaBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write meta.json: %w", err)
	}
	eventsPath := filepath.Join(sessionDir, "events.jsonl")
	if err := os.WriteFile(eventsPath, nil, 0o644); err != nil {
		return nil, fmt.Errorf("create events.jsonl: %w", err)
	}

	return &Recorder{
		Dir:  sessionDir,
		Meta: meta,
	}, nil
}

// OpenSession opens an existing recording directory if `meta.json` exists.
func OpenSession(sessionDir string) (*Recorder, error) {
	metaPath := filepath.Join(sessionDir, "meta.json")
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var meta SessionMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("parse %s: %w", metaPath, err)
	}
	return &Recorder{
		Dir:  sessionDir,
		Meta: meta,
	}, nil
}

// ComputeViewportDigest returns a hex SHA-256 digest of the cursor state and ANSI/text content.
func ComputeViewportDigest(snap *tmux.CaptureResult) string {
	if snap == nil {
		return ""
	}
	content := snap.ANSI
	if content == "" {
		content = snap.Text
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%v:%s", snap.CursorX, snap.CursorY, snap.CursorVisible, content)))
	return hex.EncodeToString(sum[:])
}

// RecordSnapshot records an action event (`start`, `exec`, `send`, `click`, `scroll`, `capture`)
// or a differential screen update (`frame`). When `eventType == "frame"` and the screen digest
// has not changed since the previous frame, RecordSnapshot returns `(nil, nil)` without writing.
func (r *Recorder) RecordSnapshot(
	eventType string,
	summary string,
	exitCode *int,
	durationMs int64,
	snap *tmux.CaptureResult,
	shotCfg config.ScreenshotConfig,
) (*Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	existing, err := r.ReadEvents()
	if err != nil {
		return nil, err
	}

	nextSeq := 1
	var lastElapsed int64
	if len(existing) > 0 {
		last := existing[len(existing)-1]
		nextSeq = last.Seq + 1
		lastElapsed = last.ElapsedMs
	}

	lastDigest, lastFrameRel := r.readLastDigest()
	curDigest := ComputeViewportDigest(snap)

	if eventType == "frame" && curDigest != "" && curDigest == lastDigest && lastFrameRel != "" {
		return nil, nil
	}

	frameRel := lastFrameRel
	if snap != nil && (curDigest != lastDigest || frameRel == "") {
		ansiText := snap.ANSI
		if ansiText == "" {
			ansiText = snap.Text
		}
		cols := snap.Cols
		if cols <= 0 {
			cols = r.Meta.Cols
		}
		rows := snap.Rows
		if rows <= 0 {
			rows = r.Meta.Rows
		}
		pngBytes, err := render.RenderPNG(render.RasterOptions{
			Session:       r.Meta.Session,
			ANSI:          ansiText,
			Cols:          cols,
			Rows:          rows,
			CursorX:       snap.CursorX,
			CursorY:       snap.CursorY,
			CursorVisible: snap.CursorVisible,
			ShowCursor:    shotCfg.ShowCursor,
			Ruler:         shotCfg.Ruler,
			Font:          shotCfg.Font,
			FontSize:      shotCfg.FontSize,
			Theme:         shotCfg.Theme,
		})
		if err != nil {
			return nil, fmt.Errorf("render frame PNG: %w", err)
		}
		frameRel = filepath.ToSlash(filepath.Join("frames", fmt.Sprintf("%06d.png", nextSeq)))
		frameAbs := filepath.Join(r.Dir, frameRel)
		if err := os.MkdirAll(filepath.Dir(frameAbs), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(frameAbs, pngBytes, 0o644); err != nil {
			return nil, fmt.Errorf("write frame %s: %w", frameAbs, err)
		}
		r.writeLastDigest(curDigest, frameRel)
	}

	now := time.Now().UTC()
	elapsedMs := now.UnixMilli() - r.Meta.StartUnixMs
	if elapsedMs < lastElapsed {
		elapsedMs = lastElapsed
	}

	var frameAbsPath string
	if frameRel != "" {
		frameAbsPath = filepath.Join(r.Dir, filepath.FromSlash(frameRel))
	}

	ev := Event{
		Seq:        nextSeq,
		ElapsedMs:  elapsedMs,
		Timestamp:  now.Format(time.RFC3339Nano),
		Type:       eventType,
		Summary:    summary,
		ExitCode:   exitCode,
		DurationMs: durationMs,
		Frame:      frameRel,
		FramePath:  frameAbsPath,
	}

	if err := r.appendEvent(ev); err != nil {
		return nil, err
	}
	return &ev, nil
}

// ReadEvents reads all recorded events from `events.jsonl` in chronological order.
func (r *Recorder) ReadEvents() ([]Event, error) {
	eventsPath := filepath.Join(r.Dir, "events.jsonl")
	f, err := os.Open(eventsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var events []Event
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.FramePath == "" && ev.Frame != "" {
			ev.FramePath = filepath.Join(r.Dir, filepath.FromSlash(ev.Frame))
		}
		events = append(events, ev)
	}
	return events, scanner.Err()
}

func (r *Recorder) appendEvent(ev Event) error {
	eventsPath := filepath.Join(r.Dir, "events.jsonl")
	f, err := os.OpenFile(eventsPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open events.jsonl: %w", err)
	}
	defer f.Close()

	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(ev); err != nil {
		return err
	}
	_, err = f.WriteString(buf.String())
	return err
}

func (r *Recorder) readLastDigest() (string, string) {
	data, err := os.ReadFile(filepath.Join(r.Dir, "last.digest"))
	if err != nil {
		return "", ""
	}
	parts := strings.SplitN(strings.TrimSpace(string(data)), "\t", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

func (r *Recorder) writeLastDigest(digest, frameRel string) {
	_ = os.WriteFile(filepath.Join(r.Dir, "last.digest"), []byte(digest+"\t"+frameRel), 0o644)
}
