package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/amagyar/taimux/internal/tmux"
	"golang.org/x/sys/unix"
)

// collection uses a policy-local FIFO and a host-owned spool. The FIFO writer
// runs inside tmux's policy; the collector can only copy framed pane bytes into
// derived job files. It owns no command-execution interface and survives a
// controller or observer disconnect.
func (c *controller) startCollection(ctx context.Context) error {
	pane, err := c.client.RuntimePane(ctx, c.info.Name)
	if err != nil {
		return err
	}
	if _, err = privateDir(filepath.Join(c.dir, "jobs")); err != nil {
		return err
	}
	path := filepath.Join(pane.ExchangeDir, "output.fifo")
	if err = unix.Mkfifo(path, 0600); err != nil && !errors.Is(err, unix.EEXIST) {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeNamedPipe == 0 {
		return fmt.Errorf("output tap path is not a FIFO")
	}
	lock, err := os.OpenFile(filepath.Join(c.dir, "collector.lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	alreadyLive := errors.Is(err, unix.EWOULDBLOCK)
	expectedPID := 0
	if err == nil {
		_ = unix.Flock(int(lock.Fd()), unix.LOCK_UN)
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		log, err := os.OpenFile(filepath.Join(c.dir, "collector.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
		if err != nil {
			return err
		}
		cmd := exec.Command(exe, "__taimux-runtime", "collector", c.client.Socket, c.info.Name, c.info.ID, c.client.Binary)
		cmd.Stdout, cmd.Stderr = log, log
		cmd.SysProcAttr = &unix.SysProcAttr{Setsid: true}
		err = cmd.Start()
		log.Close()
		if err != nil {
			return err
		}
		expectedPID = cmd.Process.Pid
		go func() { _ = cmd.Wait() }()
		deadline := time.Now().Add(2 * time.Second)
		for {
			err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
			if errors.Is(err, unix.EWOULDBLOCK) {
				break
			}
			if err != nil {
				return err
			}
			_ = unix.Flock(int(lock.Fd()), unix.LOCK_UN)
			if time.Now().After(deadline) {
				return fmt.Errorf("output collector failed to start")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(5 * time.Millisecond):
			}
		}
	} else if !errors.Is(err, unix.EWOULDBLOCK) {
		return err
	}
	// Holding the collector lock alone is not readiness: the FIFO and spool
	// setup must be complete before the controller accepts a command.
	deadline := time.Now().Add(2 * time.Second)
	for {
		data, readErr := os.ReadFile(filepath.Join(c.dir, "collector.json"))
		var ready ControllerInfo
		if readErr == nil && json.Unmarshal(data, &ready) == nil && ready.SessionID == c.info.ID && ready.PID > 0 && (expectedPID == 0 || ready.PID == expectedPID) {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("output collector did not acknowledge readiness")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	// A restarted controller reuses the live collector and pipe without closing
	// it, so output emitted during the restart remains retained.
	if alreadyLive && c.client.HasOutputTap(ctx, c.info.Name) {
		return nil
	}
	return c.client.PipeOutput(ctx, c.info.Name, "/bin/cat > "+quote(path))
}

func runCollector(client *tmux.Client, name, id string) error {
	ctx := context.Background()
	client, err := client.Bind(ctx, name)
	if err != nil {
		return err
	}
	info, err := client.Session(ctx, name)
	if err != nil || info.ID != id {
		return fmt.Errorf("collector session identity mismatch")
	}
	dir, err := runtimeDir(client.Socket, id)
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	unlock, err := lockFile(startup, filepath.Join(dir, "collector.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	pane, err := client.RuntimePane(ctx, name)
	if err != nil {
		return err
	}
	fd, err := unix.Open(filepath.Join(pane.ExchangeDir, "output.fifo"), unix.O_RDWR|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err = atomicJSON(dir, "collector.json", ControllerInfo{SessionID: id, PID: os.Getpid()}); err != nil {
		return err
	}
	var active *jobRecord
	var file *os.File
	defer func() {
		if file != nil {
			_ = file.Sync()
			_ = file.Close()
		}
	}()
	var pending []byte
	started, closed := false, false
	lastCheck := time.Now()
	ended := false
	buf := make([]byte, 32<<10)
	for {
		n, readErr := unix.Read(fd, buf)
		if readErr != nil && !errors.Is(readErr, unix.EAGAIN) && !errors.Is(readErr, unix.EINTR) {
			return readErr
		}
		if n > 0 {
			data, err := os.ReadFile(filepath.Join(dir, "active.json"))
			var next jobRecord
			if err == nil {
				err = json.Unmarshal(data, &next)
			}
			if err != nil || next.SessionID != id {
				continue
			}
			if _, _, err := splitJob(next.ID); err != nil {
				return err
			}
			stored, err := loadJob(dir, next.ID)
			if err != nil {
				return err
			}
			if stored.State != "running" && stored.State != "interrupted" {
				continue
			}
			if active == nil || active.ID != next.ID {
				if file != nil {
					_ = file.Sync()
					file.Close()
					file = nil
				}
				active = &next
				pending = nil
				started, closed = false, false
			}
			if closed {
				continue
			}
			pending = append(pending, buf[:n]...)
			start := []byte("\x1b]777;taimux;" + active.Nonce + ";start\x07")
			end := []byte("\x1b]777;taimux;" + active.Nonce + ";end\x07")
			if !started {
				index := bytes.Index(pending, start)
				if index < 0 {
					if len(pending) >= len(start) {
						pending = pending[len(pending)-len(start)+1:]
					}
					continue
				}
				pending = pending[index+len(start):]
				started = true
				path, _ := jobPath(dir, active.ID, ".raw")
				file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
				if err != nil {
					collectorFailure(dir, active.ID, "storage_failure")
					return err
				}
			}
			index := bytes.Index(pending, end)
			writeBytes := len(pending)
			if index >= 0 {
				writeBytes = index
				closed = true
			} else {
				// Retain only a possible boundary prefix, so short live output is
				// available immediately instead of waiting for another full frame.
				for size := min(len(end)-1, len(pending)); size > 0; size-- {
					if bytes.Equal(pending[len(pending)-size:], end[:size]) {
						writeBytes -= size
						break
					}
				}
			}
			if writeBytes > 0 {
				st, err := file.Stat()
				if err != nil {
					return err
				}
				remaining := active.OutputLimit - st.Size()
				count := int64(writeBytes)
				if count > remaining {
					count = remaining
				}
				if count < 0 {
					count = 0
				}
				if count > 0 {
					if _, err = file.Write(pending[:count]); err != nil {
						collectorFailure(dir, active.ID, "storage_failure")
						return err
					}
				}
				if int64(writeBytes) > count {
					if limitMarker, err := jobPath(dir, active.ID, ".limit-exceeded"); err == nil {
						_ = os.WriteFile(limitMarker, []byte("output_limit_exceeded"), 0600)
					}
					if index < 0 {
						// The end frame already proves termination for finite output.
						// Otherwise enforce the hard cap even when SIGINT is ignored.
						_, short, _ := splitJob(active.ID)
						done := filepath.Join(active.ExchangeDir, short+".done")
						time.Sleep(20 * time.Millisecond)
						if data, err := os.ReadFile(done); err != nil || !strings.HasPrefix(string(data), active.Nonce+" ") {
							ack := filepath.Join(active.ExchangeDir, short+".budget-stopped")
							if err := client.StopForeground(ctx, name, active.PaneID, ack, active.Nonce); err != nil {
								collectorFailure(dir, active.ID, "output_limit_exceeded")
								return err
							}
							if data, err := os.ReadFile(ack); err != nil || strings.TrimSpace(string(data)) != active.Nonce+" 0" {
								collectorFailure(dir, active.ID, "output_limit_exceeded")
								return fmt.Errorf("output limit termination was not acknowledged")
							}
						}
					}
					collectorFailure(dir, active.ID, "output_limit_exceeded")
					_ = file.Sync()
					closed = true
				}
				pending = pending[writeBytes:]
			}
			if closed {
				if err = file.Sync(); err != nil {
					collectorFailure(dir, active.ID, "storage_failure")
					return err
				}
				file.Close()
				file = nil
				path, _ := jobPath(dir, active.ID, ".closed")
				if err = os.WriteFile(path, []byte(active.Nonce), 0600); err != nil {
					collectorFailure(dir, active.ID, "storage_failure")
					return err
				}
				pending = nil
			}
		}
		if time.Since(lastCheck) >= 100*time.Millisecond {
			current, err := client.Session(ctx, name)
			ended = err != nil || current.ID != id
			lastCheck = time.Now()
		}
		if ended && n <= 0 {
			return nil
		}
		if n <= 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
}
func collectorFailure(dir, id, reason string) {
	path, err := jobPath(dir, id, ".failure")
	if err == nil {
		_ = atomicFile(filepath.Dir(path), filepath.Base(path), []byte(reason))
	}
}

func (c *controller) reconcile() error {
	entries, err := os.ReadDir(filepath.Join(c.dir, "jobs"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := c.info.ID + "." + strings.TrimSuffix(entry.Name(), ".json")
		job, err := loadJob(c.dir, id)
		if err != nil {
			return err
		}
		if job.State == "running" {
			c.active = job
			if err = c.refreshLocked(false); err != nil {
				return err
			}
			if c.active != nil {
				job.State = "interrupted"
				job.Reason = "controller_restarted"
				job.OutputIncomplete = true
				if err = storeJob(c.dir, job); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
