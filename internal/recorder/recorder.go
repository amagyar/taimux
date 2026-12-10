package recorder

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
)

// SessionMeta stores metadata in `<output_dir>/runs/<run_id>/meta.json`.
type SessionMeta struct {
	SchemaVersion int                      `json:"schema_version,omitempty"`
	RunID         string                   `json:"run_id,omitempty"`
	Namespace     string                   `json:"namespace,omitempty"`
	SessionID     string                   `json:"session_id,omitempty"`
	Session       string                   `json:"session"`
	Cols          int                      `json:"cols"`
	Rows          int                      `json:"rows"`
	StartedAt     string                   `json:"started_at"`
	StartUnixMs   int64                    `json:"start_unix_ms"`
	IntervalMs    int                      `json:"interval_ms,omitempty"`
	Screenshot    *config.ScreenshotConfig `json:"screenshot,omitempty"`
}

// Event represents a single chronological entry in `events.jsonl`.
type Event struct {
	Seq        int    `json:"seq"`
	ElapsedMs  int64  `json:"elapsed_ms"`
	Timestamp  string `json:"timestamp"`
	Type       string `json:"type"`
	Summary    string `json:"summary"`
	JobID      string `json:"job_id,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	Frame      string `json:"frame,omitempty"`
	FramePath  string `json:"frame_path,omitempty"`
}

// EventOptions holds optional fields for RecordEvent.
type EventOptions struct {
	Type       string
	Summary    string
	JobID      string
	ExitCode   *int
	DurationMs int64
	Snapshot   *tmux.CaptureResult
	Screenshot config.ScreenshotConfig
}

type commitCheckpoint struct {
	SchemaVersion int    `json:"schema_version"`
	LastSeq       int    `json:"last_seq"`
	LastElapsedMs int64  `json:"last_elapsed_ms"`
	LastType      string `json:"last_type,omitempty"`
	LastDigest    string `json:"last_digest,omitempty"`
	LastFrame     string `json:"last_frame,omitempty"`
	LogOffset     int64  `json:"log_offset"`
}

type failStage string

const (
	failAfterFramePublish      failStage = "after_frame_publish"
	failDuringEventAppend      failStage = "during_event_append"
	failAfterEventSync         failStage = "after_event_sync"
	failDuringCheckpointUpdate failStage = "during_checkpoint_update"
)

// Recorder manages the flight recording directory for a single taimux session.
type Recorder struct {
	Dir      string
	Meta     SessionMeta
	mu       sync.Mutex
	readOnly bool

	// Unexported test hooks for deterministic crash-recovery and I/O verification.
	injectFail func(stage failStage) error
	onLogScan  func(bytesRead int64)
}

// OpenSession opens an existing recording directory if `meta.json` exists,
// validating directory-rooted containment without following symlinks.
func OpenSession(sessionDir string) (*Recorder, error) {
	canonical, err := canonicalRoot(sessionDir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	meta, err := readMeta(root)
	if err != nil {
		return nil, fmt.Errorf("open recording %s: %w", sessionDir, err)
	}
	return &Recorder{
		Dir:  canonical,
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

// RecordSnapshot records an action event (`start`, `exec`, `send`, `click`, `scroll`, `capture`, `wait`, `kill`)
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
	return r.RecordEvent(EventOptions{
		Type:       eventType,
		Summary:    summary,
		ExitCode:   exitCode,
		DurationMs: durationMs,
		Snapshot:   snap,
		Screenshot: shotCfg,
	})
}

// RecordEvent durably records a single event with run-scoped interprocess locking,
// atomic immutable frame publication, synced event append, and checkpoint update.
func (r *Recorder) RecordEvent(opts EventOptions) (*Event, error) {
	if r.readOnly {
		return nil, fmt.Errorf("historical recording is read-only")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	runRoot, err := os.OpenRoot(r.Dir)
	if err != nil {
		return nil, fmt.Errorf("open recording run root: %w", err)
	}
	defer runRoot.Close()

	unlock, err := lockRootFile(runRoot, "run.lock", false, true)
	if err != nil {
		return nil, err
	}
	defer unlock()

	state, err := r.loadAndRecoverStateLocked(runRoot)
	if err != nil {
		return nil, err
	}

	curDigest := ComputeViewportDigest(opts.Snapshot)
	if opts.Type == "frame" && curDigest != "" && curDigest == state.LastDigest && state.LastFrame != "" {
		return nil, nil
	}

	nextSeq := state.LastSeq + 1
	frameRel := state.LastFrame
	newDigest := state.LastDigest
	if opts.Snapshot != nil && (curDigest != state.LastDigest || frameRel == "") {
		shotCfg := opts.Screenshot
		if shotCfg.FontSize == 0 && r.Meta.Screenshot != nil {
			shotCfg = *r.Meta.Screenshot
		}
		ansiText := opts.Snapshot.ANSI
		if ansiText == "" {
			ansiText = opts.Snapshot.Text
		}
		cols := opts.Snapshot.Cols
		if cols <= 0 {
			cols = r.Meta.Cols
		}
		rows := opts.Snapshot.Rows
		if rows <= 0 {
			rows = r.Meta.Rows
		}
		pngBytes, err := render.RenderPNG(render.RasterOptions{
			Session:       r.Meta.Session,
			ANSI:          ansiText,
			Cols:          cols,
			Rows:          rows,
			CursorX:       opts.Snapshot.CursorX,
			CursorY:       opts.Snapshot.CursorY,
			CursorVisible: opts.Snapshot.CursorVisible,
			ShowCursor:    shotCfg.ShowCursor,
			Ruler:         shotCfg.Ruler,
			Font:          shotCfg.Font,
			FontSize:      shotCfg.FontSize,
			Theme:         shotCfg.Theme,
		})
		if err != nil {
			return nil, fmt.Errorf("render frame PNG: %w", err)
		}
		published, err := publishImmutableFrame(runRoot, nextSeq, pngBytes)
		if err != nil {
			return nil, err
		}
		frameRel = published
		newDigest = curDigest
		if r.injectFail != nil {
			if err := r.injectFail(failAfterFramePublish); err != nil {
				return nil, err
			}
		}
	}

	now := time.Now().UTC()
	elapsedMs := now.UnixMilli() - r.Meta.StartUnixMs
	if elapsedMs < state.LastElapsedMs {
		elapsedMs = state.LastElapsedMs
	}

	var frameAbsPath string
	if frameRel != "" {
		frameAbsPath = filepath.Join(r.Dir, filepath.FromSlash(frameRel))
	}

	ev := Event{
		Seq:        nextSeq,
		ElapsedMs:  elapsedMs,
		Timestamp:  now.Format(time.RFC3339Nano),
		Type:       opts.Type,
		Summary:    opts.Summary,
		JobID:      opts.JobID,
		ExitCode:   opts.ExitCode,
		DurationMs: opts.DurationMs,
		Frame:      frameRel,
		FramePath:  frameAbsPath,
	}

	var lineBuf bytes.Buffer
	enc := json.NewEncoder(&lineBuf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(ev); err != nil {
		return nil, err
	}
	lineBytes := lineBuf.Bytes()

	if r.injectFail != nil {
		if err := r.injectFail(failDuringEventAppend); err != nil {
			// Simulate an interrupted partial write without trailing newline.
			partial := lineBytes
			if len(partial) > 12 {
				partial = partial[:len(partial)/2]
			}
			if f, openErr := runRoot.OpenFile("events.jsonl", os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600); openErr == nil {
				_, _ = f.Write(partial)
				_ = f.Close()
			}
			return nil, err
		}
	}

	newOffset, err := appendEventSynced(runRoot, lineBytes)
	if err != nil {
		return nil, err
	}

	if r.injectFail != nil {
		if err := r.injectFail(failAfterEventSync); err != nil {
			return nil, err
		}
	}

	cp := commitCheckpoint{
		SchemaVersion: CurrentSchemaVersion,
		LastSeq:       ev.Seq,
		LastElapsedMs: ev.ElapsedMs,
		LastType:      ev.Type,
		LastDigest:    newDigest,
		LastFrame:     frameRel,
		LogOffset:     newOffset,
	}
	if r.injectFail != nil {
		if err := r.injectFail(failDuringCheckpointUpdate); err != nil {
			return nil, err
		}
	}
	if err := writeCheckpoint(runRoot, cp); err != nil {
		return nil, fmt.Errorf("update recording checkpoint: %w", err)
	}

	return &ev, nil
}

// RecordExitIfNeeded appends a single session_exit event if the last committed event
// is not already "kill" or "session_exit", using the run lock so concurrent exits never duplicate.
func (r *Recorder) RecordExitIfNeeded(shotCfg config.ScreenshotConfig) (*Event, error) {
	return r.RecordExitWithCodeIfNeeded(shotCfg, nil)
}

// RecordExitWithCodeIfNeeded appends a single session_exit event with an optional exit code
// if the last committed event is not already "kill" or "session_exit".
func (r *Recorder) RecordExitWithCodeIfNeeded(shotCfg config.ScreenshotConfig, exitCode *int) (*Event, error) {
	if r == nil || r.readOnly {
		return nil, nil
	}
	r.mu.Lock()
	runRoot, err := os.OpenRoot(r.Dir)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	unlock, err := lockRootFile(runRoot, "run.lock", false, true)
	if err != nil {
		_ = runRoot.Close()
		r.mu.Unlock()
		return nil, err
	}
	state, err := r.loadAndRecoverStateLocked(runRoot)
	alreadyEnded := err == nil && (state.LastType == "kill" || state.LastType == "session_exit")
	unlock()
	_ = runRoot.Close()
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if alreadyEnded {
		return nil, nil
	}
	summary := "session ended"
	if exitCode != nil {
		summary = fmt.Sprintf("session ended (exit %d)", *exitCode)
	}
	return r.RecordEvent(EventOptions{
		Type:       "session_exit",
		Summary:    summary,
		ExitCode:   exitCode,
		Screenshot: shotCfg,
	})
}

func publishImmutableFrame(runRoot *os.Root, seq int, pngBytes []byte) (string, error) {
	framesDir, err := openDirNoFollow(runRoot, "frames")
	if err != nil {
		return "", fmt.Errorf("open frames directory: %w", err)
	}
	defer framesDir.Close()

	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	tmpName := fmt.Sprintf(".tmp-frame-%06d-%s.png", seq, hex.EncodeToString(nonce[:]))
	f, err := framesDir.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return "", fmt.Errorf("create temp frame: %w", err)
	}
	_, writeErr := f.Write(pngBytes)
	var syncErr error
	if writeErr == nil {
		syncErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		_ = framesDir.Remove(tmpName)
		return "", fmt.Errorf("write temp frame: %w", writeErr)
	}
	if syncErr != nil {
		_ = framesDir.Remove(tmpName)
		return "", fmt.Errorf("sync temp frame: %w", syncErr)
	}
	if closeErr != nil {
		_ = framesDir.Remove(tmpName)
		return "", fmt.Errorf("close temp frame: %w", closeErr)
	}

	// Publish atomically without ever overwriting an existing frame file.
	finalName := fmt.Sprintf("%06d.png", seq)
	if err := framesDir.Link(tmpName, finalName); err != nil {
		if !os.IsExist(err) {
			_ = framesDir.Remove(tmpName)
			return "", fmt.Errorf("publish frame %s: %w", finalName, err)
		}
		// Never reuse or overwrite an existing (possibly orphaned or committed) frame path.
		for {
			var suffix [6]byte
			if _, randErr := rand.Read(suffix[:]); randErr != nil {
				_ = framesDir.Remove(tmpName)
				return "", randErr
			}
			finalName = fmt.Sprintf("%06d-%s.png", seq, hex.EncodeToString(suffix[:]))
			if linkErr := framesDir.Link(tmpName, finalName); linkErr == nil {
				break
			} else if !os.IsExist(linkErr) {
				_ = framesDir.Remove(tmpName)
				return "", fmt.Errorf("publish unique frame %s: %w", finalName, linkErr)
			}
		}
	}
	_ = framesDir.Remove(tmpName)
	_ = syncDir(framesDir)
	return "frames/" + finalName, nil
}

func appendEventSynced(runRoot *os.Root, lineBytes []byte) (int64, error) {
	f, err := runRoot.OpenFile("events.jsonl", os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open events.jsonl: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return 0, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return 0, fmt.Errorf("events.jsonl must be a regular file")
	}
	if _, err := f.Write(lineBytes); err != nil {
		_ = f.Close()
		return 0, fmt.Errorf("append events.jsonl: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return 0, fmt.Errorf("sync events.jsonl: %w", err)
	}
	afterInfo, err := f.Stat()
	closeErr := f.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	return afterInfo.Size(), nil
}

func readCheckpoint(runRoot *os.Root) (*commitCheckpoint, error) {
	data, err := readFileNoFollow(runRoot, "checkpoint.json")
	if err != nil {
		return nil, err
	}
	var cp commitCheckpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return nil, err
	}
	if cp.LastSeq < 0 || cp.LogOffset < 0 {
		return nil, fmt.Errorf("invalid checkpoint values")
	}
	return &cp, nil
}

func writeCheckpoint(runRoot *os.Root, cp commitCheckpoint) error {
	data, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	return writeFileAtomic(runRoot, "checkpoint.json", data)
}

// loadAndRecoverStateLocked loads the committed writer state under run.lock.
// When checkpoint.json matches events.jsonl size, it avoids reading events.jsonl entirely.
// Otherwise it scans only the tail after the validated checkpoint (or from 0 if no valid
// checkpoint exists), quarantining an incomplete final line and rejecting interior corruption.
func (r *Recorder) loadAndRecoverStateLocked(runRoot *os.Root) (commitCheckpoint, error) {
	f, err := runRoot.OpenFile("events.jsonl", os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return commitCheckpoint{}, fmt.Errorf("open events.jsonl: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return commitCheckpoint{}, err
	}
	if !info.Mode().IsRegular() {
		return commitCheckpoint{}, fmt.Errorf("events.jsonl must be a regular file")
	}
	fileSize := info.Size()

	cp, cpErr := readCheckpoint(runRoot)
	if cpErr == nil && cp != nil && cp.LogOffset == fileSize {
		// Fast path: checkpoint is completely up-to-date; zero bytes read from events.jsonl.
		return *cp, nil
	}

	var state commitCheckpoint
	var startOffset int64
	if cpErr == nil && cp != nil && cp.LogOffset <= fileSize {
		state = *cp
		startOffset = cp.LogOffset
	} else {
		state = commitCheckpoint{SchemaVersion: CurrentSchemaVersion}
		startOffset = 0
	}

	if startOffset > 0 {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return commitCheckpoint{}, err
		}
	}

	raw, err := io.ReadAll(f)
	if err != nil {
		return commitCheckpoint{}, fmt.Errorf("read events.jsonl tail: %w", err)
	}
	if r.onLogScan != nil && len(raw) > 0 {
		r.onLogScan(int64(len(raw)))
	}

	committedOffset := startOffset
	var truncatedTail []byte
	pos := 0
	for pos < len(raw) {
		nlIdx := bytes.IndexByte(raw[pos:], '\n')
		hasNewline := nlIdx >= 0
		var line []byte
		var nextPos int
		if hasNewline {
			line = raw[pos : pos+nlIdx]
			nextPos = pos + nlIdx + 1
		} else {
			line = raw[pos:]
			nextPos = len(raw)
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			if hasNewline {
				committedOffset = startOffset + int64(nextPos)
			} else {
				truncatedTail = raw[pos:]
			}
			pos = nextPos
			continue
		}

		var ev Event
		if err := json.Unmarshal(trimmed, &ev); err != nil {
			isFinalLine := nextPos == len(raw)
			if isFinalLine && !hasNewline {
				// Incomplete final line (interrupted append): quarantine and truncate.
				truncatedTail = raw[pos:]
				break
			}
			// Interior corruption (or corrupt complete line followed by newline/more data): fail explicitly.
			return commitCheckpoint{}, fmt.Errorf("corrupt interior event in events.jsonl at offset %d: %w", startOffset+int64(pos), err)
		}
		if !hasNewline {
			// Valid JSON without trailing newline at EOF is still an incomplete line append;
			// quarantine so subsequent appends don't concatenate onto it.
			truncatedTail = raw[pos:]
			break
		}
		if ev.Seq <= state.LastSeq {
			return commitCheckpoint{}, fmt.Errorf("corrupt interior event in events.jsonl at offset %d: non-increasing sequence %d (last=%d)", startOffset+int64(pos), ev.Seq, state.LastSeq)
		}
		state.LastSeq = ev.Seq
		if ev.ElapsedMs > state.LastElapsedMs {
			state.LastElapsedMs = ev.ElapsedMs
		}
		state.LastType = ev.Type
		if ev.Frame != "" {
			state.LastFrame = ev.Frame
		}
		// If we caught up from events.jsonl without matching checkpoint digest, clear LastDigest
		// so the next changed/sampled snapshot isn't falsely skipped.
		if startOffset == 0 || committedOffset < startOffset+int64(nextPos) {
			state.LastDigest = ""
		}
		committedOffset = startOffset + int64(nextPos)
		pos = nextPos
	}

	if len(truncatedTail) > 0 {
		if err := quarantineTail(runRoot, truncatedTail); err != nil {
			return commitCheckpoint{}, fmt.Errorf("quarantine truncated tail: %w", err)
		}
		if err := f.Truncate(committedOffset); err != nil {
			return commitCheckpoint{}, fmt.Errorf("truncate incomplete tail: %w", err)
		}
		if err := f.Sync(); err != nil {
			return commitCheckpoint{}, fmt.Errorf("sync truncated events.jsonl: %w", err)
		}
	}

	state.SchemaVersion = CurrentSchemaVersion
	state.LogOffset = committedOffset
	if err := writeCheckpoint(runRoot, state); err != nil {
		return commitCheckpoint{}, fmt.Errorf("write recovered checkpoint: %w", err)
	}
	return state, nil
}

func quarantineTail(runRoot *os.Root, data []byte) error {
	if err := runRoot.Mkdir("quarantine", 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	qDir, err := openDirNoFollow(runRoot, "quarantine")
	if err != nil {
		return err
	}
	defer qDir.Close()
	var nonce [4]byte
	_, _ = rand.Read(nonce[:])
	name := fmt.Sprintf("tail-%d-%s.bin", time.Now().UTC().UnixNano(), hex.EncodeToString(nonce[:]))
	return writeExclusive(qDir, name, data)
}

// ReadEvents reads all committed recorded events from `events.jsonl` in chronological order.
// It acquires a shared run lock when present, ignores an incomplete uncommitted final line,
// and returns an explicit error on corrupt interior records.
func (r *Recorder) ReadEvents() ([]Event, error) {
	runRoot, err := os.OpenRoot(r.Dir)
	if err != nil {
		return nil, err
	}
	defer runRoot.Close()

	unlock, err := lockRootFile(runRoot, "run.lock", true, false)
	if err != nil {
		return nil, err
	}
	defer unlock()

	f, err := runRoot.OpenFile("events.jsonl", os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("events.jsonl must be a regular file")
	}

	var events []Event
	reader := bufio.NewReaderSize(f, 64*1024)
	var offset int64
	for {
		line, readErr := reader.ReadBytes('\n')
		hasNewline := len(line) > 0 && line[len(line)-1] == '\n'
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var ev Event
			if err := json.Unmarshal(trimmed, &ev); err != nil {
				if errors.Is(readErr, io.EOF) && !hasNewline {
					// Uncommitted truncated tail at EOF: return committed prefix.
					break
				}
				return nil, fmt.Errorf("corrupt interior event in events.jsonl at offset %d: %w", offset, err)
			}
			if errors.Is(readErr, io.EOF) && !hasNewline {
				// Unterminated final line is not yet committed.
				break
			}
			if ev.Frame != "" {
				if validRel, err := ValidateFrameRelPath(ev.Frame); err == nil {
					ev.Frame = validRel
					ev.FramePath = filepath.Join(r.Dir, filepath.FromSlash(validRel))
				}
			}
			events = append(events, ev)
		}
		offset += int64(len(line))
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	return events, nil
}
