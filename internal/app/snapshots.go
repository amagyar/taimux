package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
)

const (
	// DefaultCaptureMaxBytes is the default per-page text budget (64 KiB).
	DefaultCaptureMaxBytes = 64 << 10
	// MaxCaptureMaxBytes is the maximum allowed per-page text budget (1 MiB).
	MaxCaptureMaxBytes = 1 << 20
	// MaxSnapshotRetainedBytes is the maximum retained text in a single capture snapshot (16 MiB).
	MaxSnapshotRetainedBytes = 16 << 20
	// MaxNamespaceSnapshotCacheBytes is the namespace-wide snapshot cache budget (128 MiB).
	MaxNamespaceSnapshotCacheBytes = 128 << 20
	// SnapshotSlidingExpiry is the sliding idle TTL for cached capture snapshots.
	SnapshotSlidingExpiry = 5 * time.Minute
)

type cachedSnapshot struct {
	SnapshotID        string             `json:"snapshot_id"`
	SessionID         string             `json:"session_id"`
	Session           string             `json:"session"`
	Cols              int                `json:"cols"`
	Rows              int                `json:"rows"`
	CursorX           int                `json:"cursor_x"`
	CursorY           int                `json:"cursor_y"`
	CursorVisible     bool               `json:"cursor_visible"`
	ForegroundCommand string             `json:"foreground_command"`
	Protection        string             `json:"protection,omitempty"`
	Watchers          int                `json:"watchers"`
	PaneDead          bool               `json:"pane_dead,omitempty"`
	ExitCode          *int               `json:"exit_code,omitempty"`
	Text              string             `json:"text"`
	Styles            []render.StyleSpan `json:"styles,omitempty"`
	ViewportStartRow  int                `json:"viewport_start_row"`
	OmittedRows       int                `json:"omitted_rows"`
	OmittedBytes      int64              `json:"omitted_bytes"`
}

type snapshotIndexEntry struct {
	SnapshotID     string    `json:"snapshot_id"`
	SessionID      string    `json:"session_id"`
	SizeBytes      int64     `json:"size_bytes"`
	LastAccessedAt time.Time `json:"last_accessed_at"`
}

type snapshotIndex struct {
	Entries map[string]snapshotIndexEntry `json:"entries"`
}

func snapshotCacheDir(namespace string) (string, error) {
	root, err := privateDir(filepath.Join("/tmp", fmt.Sprintf("taimux-state-%d", os.Getuid()), "snapshots"))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(namespace))
	return privateDir(filepath.Join(root, hex.EncodeToString(sum[:8])))
}

func loadOrCreateCacheKey(cacheDir string) ([]byte, error) {
	keyPath := filepath.Join(cacheDir, "cache.key")
	if data, err := os.ReadFile(keyPath); err == nil && len(data) == 32 {
		return data, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := atomicFile(cacheDir, "cache.key", key); err != nil {
		return nil, err
	}
	return key, nil
}

func encodeCursorToken(key []byte, namespace, sessionID, snapshotID string, offset int) string {
	payload := fmt.Sprintf("v1.%s.%d", snapshotID, offset)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(namespace))
	mac.Write([]byte{0})
	mac.Write([]byte(sessionID))
	mac.Write([]byte{0})
	mac.Write([]byte(payload))
	tag := hex.EncodeToString(mac.Sum(nil)[:16])
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "." + tag))
}

func decodeCursorToken(key []byte, namespace, sessionID, cursor string) (snapshotID string, offset int, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", 0, &Error{Code: "invalid_cursor", Message: "malformed capture cursor"}
	}
	parts := strings.Split(string(raw), ".")
	if len(parts) != 4 || parts[0] != "v1" || len(parts[1]) != 32 {
		return "", 0, &Error{Code: "invalid_cursor", Message: "malformed capture cursor"}
	}
	if _, err := hex.DecodeString(parts[1]); err != nil {
		return "", 0, &Error{Code: "invalid_cursor", Message: "malformed capture cursor"}
	}
	off, err := strconv.Atoi(parts[2])
	if err != nil || off < 0 {
		return "", 0, &Error{Code: "invalid_cursor", Message: "malformed capture cursor offset"}
	}
	payload := fmt.Sprintf("v1.%s.%d", parts[1], off)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(namespace))
	mac.Write([]byte{0})
	mac.Write([]byte(sessionID))
	mac.Write([]byte{0})
	mac.Write([]byte(payload))
	wantTag := hex.EncodeToString(mac.Sum(nil)[:16])
	if subtle.ConstantTimeCompare([]byte(parts[3]), []byte(wantTag)) != 1 {
		return "", 0, &Error{Code: "invalid_cursor", Message: "cursor is invalid or belongs to a different session"}
	}
	return parts[1], off, nil
}

// retainSnapshotText enforces the 16 MiB retained-text cap by keeping the newest
// complete rows within maxRetained bytes and shifting viewport_start_row / style spans.
func retainSnapshotText(res *tmux.CaptureResult, maxRetained int) cachedSnapshot {
	snap := cachedSnapshot{
		Session:           res.Session,
		Cols:              res.Cols,
		Rows:              res.Rows,
		CursorX:           res.CursorX,
		CursorY:           res.CursorY,
		CursorVisible:     res.CursorVisible,
		ForegroundCommand: res.ForegroundCommand,
		Protection:        res.Protection,
		Watchers:          res.Watchers,
		PaneDead:          res.PaneDead,
		ExitCode:          res.ExitCode,
		Text:              res.Text,
		Styles:            res.Styles,
		ViewportStartRow:  res.ViewportStartRow,
	}
	if len(res.Text) <= maxRetained {
		return snap
	}

	// Retain newest complete rows within maxRetained bytes.
	lines := strings.Split(res.Text, "\n")
	keptStart := len(lines)
	keptBytes := 0
	for i := len(lines) - 1; i >= 0; i-- {
		add := len(lines[i])
		if keptStart < len(lines) {
			add++ // newline separator
		}
		if keptBytes+add > maxRetained {
			break
		}
		keptBytes += add
		keptStart = i
	}

	if keptStart == len(lines) {
		// Even the single newest row exceeds maxRetained: keep its trailing complete graphemes.
		lastLine := lines[len(lines)-1]
		dropTarget := len(lastLine) - maxRetained
		cut := 0
		for cut < dropTarget && cut < len(lastLine) {
			cut += render.NextGraphemeByteLen(lastLine[cut:])
		}
		retained := lastLine[cut:]
		snap.Text = retained
		snap.OmittedRows = len(lines) - 1
		snap.OmittedBytes = int64(len(res.Text) - len(retained))
		snap.ViewportStartRow = 0
		snap.Styles = nil
		return snap
	}

	retained := strings.Join(lines[keptStart:], "\n")
	omittedRows := keptStart
	omittedBytes := int64(len(res.Text) - len(retained))
	snap.Text = retained
	snap.OmittedRows = omittedRows
	snap.OmittedBytes = omittedBytes
	if snap.ViewportStartRow >= omittedRows {
		snap.ViewportStartRow -= omittedRows
	} else {
		snap.ViewportStartRow = 0
	}

	if len(res.Styles) > 0 {
		filtered := make([]render.StyleSpan, 0, len(res.Styles))
		for _, sp := range res.Styles {
			if sp.Row < omittedRows {
				continue
			}
			sp.Row -= omittedRows
			filtered = append(filtered, sp)
		}
		snap.Styles = filtered
	}
	return snap
}

func positionAtByteOffset(text string, offset int) (row, col int) {
	if offset > len(text) {
		offset = len(text)
	}
	pos := 0
	for pos < offset {
		if text[pos] == '\n' {
			row++
			col = 0
			pos++
			continue
		}
		_, w, n := render.NextGrapheme(text[pos:offset])
		if n <= 0 {
			break
		}
		col += w
		pos += n
	}
	return row, col
}

func sliceSnapshotPage(snap cachedSnapshot, offset, maxBytes int) (pageText string, nextOffset int, startRow, startCol int, pageStyles []render.StyleSpan, err error) {
	if maxBytes <= 0 {
		maxBytes = DefaultCaptureMaxBytes
	}
	if maxBytes > MaxCaptureMaxBytes {
		return "", 0, 0, 0, nil, invalid("max_bytes", fmt.Sprintf("must be between 1 and %d", MaxCaptureMaxBytes))
	}
	if offset < 0 || offset > len(snap.Text) {
		return "", 0, 0, 0, nil, &Error{Code: "invalid_cursor", Message: "cursor offset out of range"}
	}

	startRow, startCol = positionAtByteOffset(snap.Text, offset)
	if offset == len(snap.Text) {
		return "", offset, startRow, startCol, nil, nil
	}

	pos := offset
	endRow, endCol := startRow, startCol
	for pos < len(snap.Text) {
		var stepLen, stepW int
		var isNewline bool
		if snap.Text[pos] == '\n' {
			stepLen = 1
			isNewline = true
		} else {
			_, stepW, stepLen = render.NextGrapheme(snap.Text[pos:])
		}
		if (pos-offset)+stepLen > maxBytes {
			if pos == offset {
				return "", 0, 0, 0, nil, &Error{
					Code:    "budget_too_small",
					Message: fmt.Sprintf("max_bytes: budget %d cannot hold next grapheme cluster (%d bytes required)", maxBytes, stepLen),
				}
			}
			break
		}
		pos += stepLen
		if isNewline {
			endRow++
			endCol = 0
		} else {
			endCol += stepW
		}
	}

	pageText = snap.Text[offset:pos]
	nextOffset = pos

	if len(snap.Styles) > 0 {
		pageStyles = filterStylesForRange(snap.Styles, startRow, startCol, endRow, endCol)
	}
	return pageText, nextOffset, startRow, startCol, pageStyles, nil
}

func filterStylesForRange(styles []render.StyleSpan, startRow, startCol, endRow, endCol int) []render.StyleSpan {
	var out []render.StyleSpan
	for _, sp := range styles {
		if sp.Row < startRow || sp.Row > endRow {
			continue
		}
		if sp.Row == startRow && sp.EndCol < startCol {
			continue
		}
		if sp.Row == endRow && endCol > 0 && sp.StartCol >= endCol {
			continue
		}
		out = append(out, sp)
	}
	return out
}

func (s *Service) paginateCaptureResult(ctx context.Context, sessionID string, res *tmux.CaptureResult, maxBytes int) (*tmux.CaptureResult, error) {
	return s.paginateCaptureResultWithLimit(ctx, sessionID, res, maxBytes, MaxSnapshotRetainedBytes)
}

func (s *Service) paginateCaptureResultWithLimit(ctx context.Context, sessionID string, res *tmux.CaptureResult, maxBytes, maxRetained int) (*tmux.CaptureResult, error) {
	if res == nil {
		return nil, nil
	}
	if maxBytes == 0 {
		maxBytes = DefaultCaptureMaxBytes
	}
	if maxBytes < 1 || maxBytes > MaxCaptureMaxBytes {
		return nil, invalid("max_bytes", fmt.Sprintf("must be between 1 and %d", MaxCaptureMaxBytes))
	}

	snap := retainSnapshotText(res, maxRetained)
	snap.SessionID = sessionID

	pageText, nextOffset, startRow, startCol, pageStyles, err := sliceSnapshotPage(snap, 0, maxBytes)
	if err != nil {
		return nil, err
	}
	hasMore := nextOffset < len(snap.Text)
	truncated := hasMore || snap.OmittedBytes > 0

	// Preserve ordinary small viewport captures without touching the snapshot cache.
	if !truncated {
		res.Text = pageText
		res.ViewportStartRow = snap.ViewportStartRow
		res.Styles = pageStyles
		return res, nil
	}

	snap.SnapshotID = token()
	cacheDir, err := snapshotCacheDir(s.Client.Socket)
	if err != nil {
		return nil, err
	}
	key, err := s.storeSnapshot(ctx, cacheDir, snap)
	if err != nil {
		return nil, err
	}

	res.Text = pageText
	res.Styles = pageStyles
	res.ViewportStartRow = snap.ViewportStartRow
	res.SnapshotID = snap.SnapshotID
	res.HasMore = hasMore
	res.Truncated = truncated
	res.TextStartRow = startRow
	res.TextStartCol = startCol
	res.OmittedRows = snap.OmittedRows
	res.OmittedBytes = snap.OmittedBytes
	if hasMore {
		res.NextCursor = encodeCursorToken(key, s.Client.Socket, sessionID, snap.SnapshotID, nextOffset)
	}
	return res, nil
}

func (s *Service) storeSnapshot(ctx context.Context, cacheDir string, snap cachedSnapshot) ([]byte, error) {
	unlock, err := lockFile(ctx, filepath.Join(cacheDir, "cache.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()

	key, err := loadOrCreateCacheKey(cacheDir)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	if err := atomicFile(cacheDir, snap.SnapshotID+".json", data); err != nil {
		return nil, err
	}

	idx := loadSnapshotIndexUnlocked(cacheDir)
	now := time.Now().UTC()
	idx.Entries[snap.SnapshotID] = snapshotIndexEntry{
		SnapshotID:     snap.SnapshotID,
		SessionID:      snap.SessionID,
		SizeBytes:      int64(len(data)),
		LastAccessedAt: now,
	}
	evictSnapshotsUnlocked(cacheDir, idx, now, s.snapshotTTL(), s.snapshotCacheBudget())
	if err := atomicJSON(cacheDir, "index.json", idx); err != nil {
		return nil, err
	}
	return key, nil
}

// ContinueCapture reads the next page of an existing cached capture snapshot.
func (s *Service) ContinueCapture(ctx context.Context, sessionName, cursor string, maxBytes int) (*tmux.CaptureResult, error) {
	if maxBytes == 0 {
		maxBytes = DefaultCaptureMaxBytes
	}
	if maxBytes < 1 || maxBytes > MaxCaptureMaxBytes {
		return nil, invalid("max_bytes", fmt.Sprintf("must be between 1 and %d", MaxCaptureMaxBytes))
	}
	info, err := s.Session(ctx, sessionName)
	if err != nil {
		return nil, err
	}
	cacheDir, err := snapshotCacheDir(s.Client.Socket)
	if err != nil {
		return nil, err
	}
	unlock, err := lockFile(ctx, filepath.Join(cacheDir, "cache.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()

	key, err := loadOrCreateCacheKey(cacheDir)
	if err != nil {
		return nil, err
	}
	snapshotID, offset, err := decodeCursorToken(key, s.Client.Socket, info.ID, cursor)
	if err != nil {
		return nil, err
	}

	idx := loadSnapshotIndexUnlocked(cacheDir)
	now := time.Now().UTC()
	ttl := s.snapshotTTL()
	entry, ok := idx.Entries[snapshotID]
	if !ok {
		return nil, &Error{Code: "cursor_expired", Message: "capture cursor expired or was evicted; start a new capture"}
	}
	if entry.SessionID != info.ID {
		return nil, &Error{Code: "invalid_cursor", Message: "cursor belongs to a different session"}
	}
	if now.Sub(entry.LastAccessedAt) > ttl {
		delete(idx.Entries, snapshotID)
		_ = os.Remove(filepath.Join(cacheDir, snapshotID+".json"))
		_ = atomicJSON(cacheDir, "index.json", idx)
		return nil, &Error{Code: "cursor_expired", Message: "capture cursor expired; start a new capture"}
	}

	raw, err := os.ReadFile(filepath.Join(cacheDir, snapshotID+".json"))
	if err != nil {
		delete(idx.Entries, snapshotID)
		_ = atomicJSON(cacheDir, "index.json", idx)
		return nil, &Error{Code: "cursor_expired", Message: "capture snapshot no longer available; start a new capture"}
	}
	var snap cachedSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, &Error{Code: "cursor_expired", Message: "capture snapshot unreadable; start a new capture"}
	}
	if snap.SessionID != info.ID {
		return nil, &Error{Code: "invalid_cursor", Message: "cursor belongs to a different session"}
	}

	pageText, nextOffset, startRow, startCol, pageStyles, err := sliceSnapshotPage(snap, offset, maxBytes)
	if err != nil {
		return nil, err
	}

	// Sliding expiry refresh on valid access.
	entry.LastAccessedAt = now
	idx.Entries[snapshotID] = entry
	_ = atomicJSON(cacheDir, "index.json", idx)

	hasMore := nextOffset < len(snap.Text)
	res := &tmux.CaptureResult{
		Session:           snap.Session,
		Cols:              snap.Cols,
		Rows:              snap.Rows,
		CursorX:           snap.CursorX,
		CursorY:           snap.CursorY,
		CursorVisible:     snap.CursorVisible,
		ForegroundCommand: snap.ForegroundCommand,
		Protection:        snap.Protection,
		Watchers:          snap.Watchers,
		PaneDead:          snap.PaneDead,
		ExitCode:          snap.ExitCode,
		Text:              pageText,
		Styles:            pageStyles,
		ViewportStartRow:  snap.ViewportStartRow,
		SnapshotID:        snap.SnapshotID,
		HasMore:           hasMore,
		Truncated:         hasMore || snap.OmittedBytes > 0,
		TextStartRow:      startRow,
		TextStartCol:      startCol,
		OmittedRows:       snap.OmittedRows,
		OmittedBytes:      snap.OmittedBytes,
	}
	if hasMore {
		res.NextCursor = encodeCursorToken(key, s.Client.Socket, info.ID, snap.SnapshotID, nextOffset)
	}
	return res, nil
}

func (s *Service) snapshotTTL() time.Duration {
	if s.SnapshotTTL > 0 {
		return s.SnapshotTTL
	}
	return SnapshotSlidingExpiry
}

func (s *Service) snapshotCacheBudget() int64 {
	if s.SnapshotCacheBudget > 0 {
		return s.SnapshotCacheBudget
	}
	return MaxNamespaceSnapshotCacheBytes
}

func loadSnapshotIndexUnlocked(cacheDir string) *snapshotIndex {
	idx := &snapshotIndex{Entries: make(map[string]snapshotIndexEntry)}
	data, err := os.ReadFile(filepath.Join(cacheDir, "index.json"))
	if err != nil {
		return idx
	}
	_ = json.Unmarshal(data, idx)
	if idx.Entries == nil {
		idx.Entries = make(map[string]snapshotIndexEntry)
	}
	return idx
}

func evictSnapshotsUnlocked(cacheDir string, idx *snapshotIndex, now time.Time, ttl time.Duration, budget int64) {
	var live []snapshotIndexEntry
	var total int64
	for id, e := range idx.Entries {
		if now.Sub(e.LastAccessedAt) > ttl {
			delete(idx.Entries, id)
			_ = os.Remove(filepath.Join(cacheDir, id+".json"))
			continue
		}
		live = append(live, e)
		total += e.SizeBytes
	}
	if total <= budget {
		return
	}
	sort.Slice(live, func(i, j int) bool {
		return live[i].LastAccessedAt.Before(live[j].LastAccessedAt)
	})
	for _, e := range live {
		if total <= budget {
			break
		}
		delete(idx.Entries, e.SnapshotID)
		_ = os.Remove(filepath.Join(cacheDir, e.SnapshotID+".json"))
		total -= e.SizeBytes
	}
}
