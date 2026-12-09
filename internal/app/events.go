package app

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Event is the controller's lifecycle hook feed. Recording consumers can follow
// Seq to process accepted actions independently of any CLI/MCP observer.
type Event struct {
	Seq       int       `json:"seq"`
	SessionID string    `json:"session_id"`
	Type      string    `json:"type"`
	JobID     string    `json:"job_id,omitempty"`
	Time      time.Time `json:"time"`
}

func readEventsUnlocked(dir string) ([]Event, error) {
	f, err := os.Open(filepath.Join(dir, "actions.jsonl"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var events []Event
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		var event Event
		if err := json.Unmarshal(scan.Bytes(), &event); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, scan.Err()
}
func (c *controller) publish(kind, jobID string) error {
	return publishEvent(c.dir, c.info.ID, kind, jobID)
}
func publishEvent(dir, sessionID, kind, jobID string) error {
	unlock, err := lockFile(context.Background(), filepath.Join(dir, "actions.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	events, err := readEventsUnlocked(dir)
	if err != nil {
		return err
	}
	if kind == "start" && len(events) > 0 {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(dir, "actions.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	event := Event{Seq: len(events) + 1, SessionID: sessionID, Type: kind, JobID: jobID, Time: time.Now().UTC()}
	if err = json.NewEncoder(f).Encode(event); err != nil {
		return err
	}
	return f.Sync()
}
func (s *Service) Events(ctx context.Context, name string) ([]Event, error) {
	info, err := s.Session(ctx, name)
	if err != nil {
		return nil, err
	}
	dir, err := runtimeDir(s.Client.Socket, info.ID)
	if err != nil {
		return nil, err
	}
	unlock, err := lockFile(ctx, filepath.Join(dir, "actions.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	return readEventsUnlocked(dir)
}

// SessionEvents returns controller lifecycle events for (namespace, sessionID)
// without requiring a tmux lookup or creating runtime directories.
func SessionEvents(namespace, sessionID string) ([]Event, error) {
	dir, err := existingRuntimeDir(namespace, sessionID)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return readEventsUnlocked(dir)
}
