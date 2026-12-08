package tmux

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// Session resolves an exact session through the verified registry. Its identity
// remains stable across clients and changes when the session is replaced.
func (c *Client) Session(ctx context.Context, name string) (*SessionInfo, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("session name cannot be empty")
	}
	b, err := c.sessionClient(ctx, name)
	if err != nil {
		return nil, err
	}
	if b.record != nil {
		format, expected := "#{@taimux_id}", b.record.ID
		if b.record.Legacy {
			format, expected = "#{session_id}", b.record.TmuxID
		}
		out, stderr, err := b.runDirect(ctx, false, "display-message", "-p", "-t", b.record.TmuxID+":", format)
		if err != nil || strings.TrimSpace(out) != expected {
			return nil, fmt.Errorf("session %q identity changed (expected %q, got %q; %s)", name, expected, strings.TrimSpace(out), stderr)
		}
	}
	list, err := b.listRaw(ctx)
	if err != nil {
		return nil, err
	}
	for _, info := range list {
		if info.Name != name {
			continue
		}
		info.Protection = "legacy_unverified"
		info.ExecutionMode = "native"
		info.CleanupScope = CleanupScopeUnverified
		if b.record != nil {
			info.ID = b.record.ID
			info.PolicyVersion = b.record.PolicyVersion
			info.ExecutionMode = b.record.effectiveExecutionMode()
			info.CleanupScope = b.record.effectiveCleanupScope()
			info.RequireWatcher = b.record.RequireWatcher
			info.Protection = "unrestricted"
			if b.record.Protected {
				info.Protection = "protected"
			}
			if b.record.Legacy {
				info.Protection = "legacy_unverified"
			}
		} else {
			out, stderr, err := b.runDirect(ctx, false, "display-message", "-p", "-t", "="+name+":", "#{pid}:#{session_id}:#{session_created}")
			if err != nil {
				return nil, fmt.Errorf("resolve legacy identity: %w (%s)", err, stderr)
			}
			sum := sha256.Sum256([]byte(out))
			info.ID = "legacy-" + hex.EncodeToString(sum[:16])
		}
		if wc, wcErr := b.WatcherCount(ctx, name); wcErr == nil {
			info.Watchers = wc
		}
		return &info, nil
	}
	return nil, fmt.Errorf("session %q does not exist", name)
}

// Bind pins subsequent operations to the verified endpoint and immutable tmux
// session ID. Long-lived controllers must never re-resolve a reused name.
func (c *Client) Bind(ctx context.Context, name string) (*Client, error) {
	b, err := c.sessionClient(ctx, name)
	if err != nil {
		return nil, err
	}
	info, err := b.Session(ctx, name)
	if err != nil {
		return nil, err
	}
	if b.record == nil {
		sep := metadataSeparator()
		out, _, err := b.runDirect(ctx, false, "display-message", "-p", "-t", "="+name+":", "#{session_id}"+sep+"#{pid}")
		if err != nil {
			return nil, err
		}
		parts := strings.Split(strings.TrimSpace(out), sep)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid legacy session identity")
		}
		pid, err := strconv.Atoi(parts[1])
		if err != nil {
			return nil, err
		}
		server, err := identifyProcess(pid)
		if err != nil {
			return nil, err
		}
		b.record = &sessionRecord{ID: info.ID, Name: name, TmuxID: parts[0], Server: server, Legacy: true}
	}
	return b, nil
}

// CheckEmergencyIdentity verifies either a registered identity or the legacy
// watcher identity before application hooks record termination intent.
func (c *Client) CheckEmergencyIdentity(ctx context.Context, name, id string) (string, error) {
	bound, err := c.Bind(ctx, name)
	if err != nil {
		return "", err
	}
	expected := bound.record.ID
	if bound.record.Legacy {
		expected = fmt.Sprintf("legacy:%d:%s:%s", bound.record.Server.PID, bound.record.Server.Start, bound.record.TmuxID)
	}
	if expected != id {
		return "", fmt.Errorf("emergency target identity changed")
	}
	return bound.record.ID, nil
}
