// Package monitor implements the read-only observation layer and zero-dependency
// Terminal TUI (`taimux top`) for supervising active taimux sessions.
package monitor

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/recorder"
	"github.com/amagyar/taimux/internal/tmux"
)

const (
	DefaultPerNamespaceTimeout = 2 * time.Second
	DefaultMaxEvents           = 50
)

// SessionKey uniquely identifies a session across namespaces by immutable ID.
type SessionKey struct {
	Namespace string
	ID        string
}

// SessionEntry is the read-only summary of a single monitored session.
type SessionEntry struct {
	Namespace    string
	Info         tmux.SessionInfo
	Badge        string
	ActiveJob    *app.Job
	Recording    bool
	RecordingDir string
}

// Key returns the immutable SessionKey for this entry.
func (e SessionEntry) Key() SessionKey {
	return SessionKey{Namespace: e.Namespace, ID: e.Info.ID}
}

// EventItem is a normalized event entry for the collapsible events drawer.
type EventItem struct {
	Timestamp     string
	Type          string
	Summary       string
	JobID         string
	ExitCode      *int
	DurationMs    int64
	FromRecording bool
}

// BoardSnapshot is an immutable point-in-time view of all monitored sessions
// and the currently selected session's preview and events.
type BoardSnapshot struct {
	CollectedAt         time.Time
	Namespaces          []string
	MultiNamespace      bool
	Sessions            []SessionEntry
	Errors              []string
	SelectedKey         SessionKey
	Preview             *tmux.CaptureResult
	PreviewErr          string
	Events              []EventItem
	EventsFromRecording bool
	EventsErr           string
}

// CollectorOptions configures a read-only monitor Collector.
type CollectorOptions struct {
	// ExplicitNamespace scopes polling to a single namespace when non-empty.
	// When empty, Collector discovers all owner-verified local namespaces.
	ExplicitNamespace string
	// DefaultNamespace is included alongside discovered namespaces when
	// ExplicitNamespace is empty so legacy/unregistered sessions on the default
	// socket remain visible.
	DefaultNamespace string
	// TmuxBinary overrides the tmux binary path when non-empty.
	TmuxBinary string
	// PerNamespaceTimeout bounds each namespace list/capture call.
	PerNamespaceTimeout time.Duration
	// MaxEvents bounds the number of recent events returned in BoardSnapshot.
	MaxEvents int
}

// Collector polls taimux namespaces read-only into immutable BoardSnapshots.
type Collector struct {
	opts CollectorOptions

	// Overridable hooks for deterministic unit testing.
	discoverNamespaces  func() ([]string, error)
	listNamespace       func(ctx context.Context, namespace string) ([]tmux.SessionInfo, error)
	captureSession      func(ctx context.Context, namespace, name string) (*tmux.CaptureResult, error)
	sessionJobs         func(namespace, sessionID string) ([]app.Job, error)
	activeRecordingDir  func(namespace, sessionID string) (string, error)
	readRecordingEvents func(runDir string) ([]recorder.Event, error)
	sessionEvents       func(namespace, sessionID string) ([]app.Event, error)
}

// NewCollector constructs a production read-only Collector.
func NewCollector(opts CollectorOptions) *Collector {
	if opts.PerNamespaceTimeout <= 0 {
		opts.PerNamespaceTimeout = DefaultPerNamespaceTimeout
	}
	if opts.MaxEvents <= 0 {
		opts.MaxEvents = DefaultMaxEvents
	}
	c := &Collector{opts: opts}
	c.discoverNamespaces = tmux.DiscoverNamespaces
	c.listNamespace = func(ctx context.Context, namespace string) ([]tmux.SessionInfo, error) {
		client, err := tmux.NewClient(opts.TmuxBinary, namespace)
		if err != nil {
			return nil, err
		}
		return client.List(ctx)
	}
	c.captureSession = func(ctx context.Context, namespace, name string) (*tmux.CaptureResult, error) {
		client, err := tmux.NewClient(opts.TmuxBinary, namespace)
		if err != nil {
			return nil, err
		}
		return client.Capture(ctx, tmux.CaptureOptions{
			Session:     name,
			IncludeANSI: true,
		})
	}
	c.sessionJobs = app.SessionJobs
	c.activeRecordingDir = app.ActiveRecordingDir
	c.readRecordingEvents = func(runDir string) ([]recorder.Event, error) {
		rec, err := recorder.OpenSession(runDir)
		if err != nil {
			return nil, err
		}
		return rec.ReadEvents()
	}
	c.sessionEvents = app.SessionEvents
	return c
}

// ProtectionBadge maps session metadata to the canonical HUD badge label.
func ProtectionBadge(info tmux.SessionInfo) string {
	if strings.EqualFold(strings.TrimSpace(info.ExecutionMode), "full") {
		return "FULL"
	}
	switch strings.ToLower(strings.TrimSpace(info.Protection)) {
	case "protected":
		return "SANDBOXED"
	case "unrestricted":
		return "UNRESTRICTED"
	default:
		return "LEGACY"
	}
}

// Collect gathers a fresh read-only BoardSnapshot. If selected is empty or no
// longer present, selection falls back to the first available session.
// Preview capture and optional event loading run only for the selected session.
func (c *Collector) Collect(ctx context.Context, selected SessionKey, includeEvents bool) BoardSnapshot {
	snap := BoardSnapshot{
		CollectedAt: time.Now(),
	}

	namespaces := c.resolveNamespaces(&snap)
	snap.Namespaces = namespaces

	type nsResult struct {
		ns       string
		sessions []SessionEntry
		err      string
	}
	results := make([]nsResult, len(namespaces))
	const maxConcurrentPolls = 8
	sem := make(chan struct{}, maxConcurrentPolls)
	var wg sync.WaitGroup
	for i, ns := range namespaces {
		wg.Add(1)
		go func(idx int, namespace string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			nsCtx, cancel := context.WithTimeout(ctx, c.opts.PerNamespaceTimeout)
			sessions, err := c.listNamespace(nsCtx, namespace)
			cancel()
			if err != nil {
				results[idx] = nsResult{ns: namespace, err: fmt.Sprintf("%s: %v", namespace, err)}
				return
			}
			entries := make([]SessionEntry, 0, len(sessions))
			for _, info := range sessions {
				entry := SessionEntry{
					Namespace: namespace,
					Info:      info,
					Badge:     ProtectionBadge(info),
				}
				if info.ID != "" {
					if jobs, jErr := c.sessionJobs(namespace, info.ID); jErr == nil {
						entry.ActiveJob = pickActiveJob(jobs)
					}
					if runDir, rErr := c.activeRecordingDir(namespace, info.ID); rErr == nil && runDir != "" {
						entry.Recording = true
						entry.RecordingDir = runDir
					}
				}
				entries = append(entries, entry)
			}
			results[idx] = nsResult{ns: namespace, sessions: entries}
		}(i, ns)
	}
	wg.Wait()

	activeNS := make(map[string]struct{})
	for _, res := range results {
		if res.err != "" {
			snap.Errors = append(snap.Errors, res.err)
			continue
		}
		if len(res.sessions) > 0 {
			activeNS[res.ns] = struct{}{}
			snap.Sessions = append(snap.Sessions, res.sessions...)
		}
	}

	sort.Slice(snap.Sessions, func(i, j int) bool {
		if snap.Sessions[i].Namespace != snap.Sessions[j].Namespace {
			return snap.Sessions[i].Namespace < snap.Sessions[j].Namespace
		}
		if snap.Sessions[i].Info.Name != snap.Sessions[j].Info.Name {
			return snap.Sessions[i].Info.Name < snap.Sessions[j].Info.Name
		}
		return snap.Sessions[i].Info.ID < snap.Sessions[j].Info.ID
	})

	snap.MultiNamespace = c.opts.ExplicitNamespace == "" && len(activeNS) > 1

	if len(snap.Sessions) == 0 {
		return snap
	}

	// Resolve selected session (keep existing selection if still present).
	selectedIdx := 0
	if selected.Namespace != "" && selected.ID != "" {
		for i, s := range snap.Sessions {
			if s.Namespace == selected.Namespace && s.Info.ID == selected.ID {
				selectedIdx = i
				break
			}
		}
	}
	target := snap.Sessions[selectedIdx]
	snap.SelectedKey = target.Key()

	// Capture live ANSI preview for the selected session only.
	capCtx, cancel := context.WithTimeout(ctx, c.opts.PerNamespaceTimeout)
	preview, err := c.captureSession(capCtx, target.Namespace, target.Info.Name)
	cancel()
	if err != nil {
		snap.PreviewErr = err.Error()
	} else {
		snap.Preview = preview
	}

	if includeEvents {
		c.loadEvents(&snap, target)
	}

	return snap
}

func (c *Collector) resolveNamespaces(snap *BoardSnapshot) []string {
	if ns := strings.TrimSpace(c.opts.ExplicitNamespace); ns != "" {
		return []string{ns}
	}
	seen := make(map[string]struct{})
	var namespaces []string
	discovered, err := c.discoverNamespaces()
	if err != nil {
		snap.Errors = append(snap.Errors, fmt.Sprintf("discover: %v", err))
	}
	for _, ns := range discovered {
		ns = strings.TrimSpace(ns)
		if ns == "" {
			continue
		}
		if _, ok := seen[ns]; !ok {
			seen[ns] = struct{}{}
			namespaces = append(namespaces, ns)
		}
	}
	if def := strings.TrimSpace(c.opts.DefaultNamespace); def != "" {
		if _, ok := seen[def]; !ok {
			seen[def] = struct{}{}
			namespaces = append(namespaces, def)
		}
	}
	sort.Strings(namespaces)
	return namespaces
}

func (c *Collector) loadEvents(snap *BoardSnapshot, target SessionEntry) {
	if target.Recording && target.RecordingDir != "" {
		events, err := c.readRecordingEvents(target.RecordingDir)
		if err != nil {
			snap.EventsErr = err.Error()
			return
		}
		snap.EventsFromRecording = true
		if len(events) > c.opts.MaxEvents {
			events = events[len(events)-c.opts.MaxEvents:]
		}
		items := make([]EventItem, 0, len(events))
		for _, ev := range events {
			items = append(items, EventItem{
				Timestamp:     formatShortTime(ev.Timestamp),
				Type:          ev.Type,
				Summary:       ev.Summary,
				JobID:         ev.JobID,
				ExitCode:      ev.ExitCode,
				DurationMs:    ev.DurationMs,
				FromRecording: true,
			})
		}
		snap.Events = items
		return
	}

	if target.Info.ID == "" {
		return
	}
	events, err := c.sessionEvents(target.Namespace, target.Info.ID)
	if err != nil {
		snap.EventsErr = err.Error()
		return
	}
	if len(events) > c.opts.MaxEvents {
		events = events[len(events)-c.opts.MaxEvents:]
	}
	items := make([]EventItem, 0, len(events))
	for _, ev := range events {
		items = append(items, EventItem{
			Timestamp:     ev.Time.Local().Format("15:04:05"),
			Type:          ev.Type,
			JobID:         ev.JobID,
			FromRecording: false,
		})
	}
	snap.Events = items
}

func pickActiveJob(jobs []app.Job) *app.Job {
	if len(jobs) == 0 {
		return nil
	}
	// Prefer a running/queued job; if multiple, pick the most recently started.
	var active *app.Job
	for i := range jobs {
		j := jobs[i]
		state := strings.ToLower(strings.TrimSpace(j.State))
		if state == "running" || state == "queued" || state == "canceling" {
			if active == nil || j.StartedAt.After(active.StartedAt) {
				copyJob := j
				active = &copyJob
			}
		}
	}
	return active
}

func formatShortTime(ts string) string {
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t.Local().Format("15:04:05")
	}
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.Local().Format("15:04:05")
	}
	return ts
}
