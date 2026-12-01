package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type terminationIntent struct {
	SessionID string    `json:"session_id"`
	At        time.Time `json:"at"`
}

func (s *Service) terminating(id string) {
	dir, err := runtimeDir(s.Client.Socket, id)
	if err != nil {
		return
	}
	jobs, err := privateDir(filepath.Join(dir, "jobs"))
	if err != nil {
		return
	}
	_ = atomicJSON(jobs, "termination.intent", terminationIntent{SessionID: id, At: time.Now().UTC()})
}
func terminationAffects(dir string, job *jobRecord) bool {
	data, err := os.ReadFile(filepath.Join(dir, "jobs", "termination.intent"))
	if err != nil {
		return false
	}
	var intent terminationIntent
	if json.Unmarshal(data, &intent) != nil || intent.SessionID != job.SessionID {
		return false
	}
	return job.FinishedAt == nil || !job.FinishedAt.Before(intent.At)
}
