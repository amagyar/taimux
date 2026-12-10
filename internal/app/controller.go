package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/amagyar/taimux/internal/tmux"
	"golang.org/x/sys/unix"
)

const maxRPCRequest = 2 << 20
const maxRPCResponse = 8 << 20

// The private helper entry works in the CLI and in integration-test binaries.
// It accepts only a namespace and immutable session identity; it is not an
// endpoint/PID broker. No request can choose a host execution environment.
func init() {
	if len(os.Args) < 2 || os.Args[1] != "__taimux-runtime" {
		return
	}
	if len(os.Args) != 7 {
		os.Exit(2)
	}
	c, err := tmux.NewClient(os.Args[6], os.Args[3])
	if err == nil {
		switch os.Args[2] {
		case "controller":
			err = runController(c, os.Args[4], os.Args[5])
		case "collector":
			err = runCollector(c, os.Args[4], os.Args[5])
		default:
			err = fmt.Errorf("unknown private runtime operation")
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type rpcRequest struct {
	Method    string          `json:"method"`
	SessionID string          `json:"session_id"`
	Args      json.RawMessage `json:"args,omitempty"`
}
type rpcResponse struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

type ControllerInfo struct {
	SessionID string `json:"session_id"`
	PID       int    `json:"pid"`
}

func (s *Service) Controller(ctx context.Context, name string) (*ControllerInfo, error) {
	info, err := s.Session(ctx, name)
	if err != nil {
		return nil, err
	}
	var result ControllerInfo
	if err = s.rpc(ctx, info, "ping", struct{}{}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func privateDir(path string) (string, error) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || !ok || int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("unsafe runtime directory %q", path)
	}
	return filepath.EvalSymlinks(path)
}
func runtimeDir(namespace, id string) (string, error) {
	if !validIdentity(id) {
		return "", invalid("session_id", "invalid immutable identity")
	}
	// Reuse the host-state root excluded from every registered sandbox policy,
	// including policies granting a broad writable /tmp ancestor.
	root, err := privateDir(filepath.Join("/tmp", fmt.Sprintf("taimux-state-%d", os.Getuid()), "agents"))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(namespace))
	parent, err := privateDir(filepath.Join(root, hex.EncodeToString(sum[:8])))
	if err != nil {
		return "", err
	}
	return privateDir(filepath.Join(parent, id))
}

func existingRuntimeDir(namespace, id string) (string, error) {
	if !validIdentity(id) {
		return "", invalid("job_id", "invalid session identity")
	}
	sum := sha256.Sum256([]byte(namespace))
	path := filepath.Join("/tmp", fmt.Sprintf("taimux-state-%d", os.Getuid()), "agents", hex.EncodeToString(sum[:8]), id)
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || !ok || int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("unsafe job state directory")
	}
	return filepath.EvalSymlinks(path)
}
func validIdentity(id string) bool {
	id = strings.TrimPrefix(id, "legacy-")
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}
func lockFile(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); _ = f.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (s *Service) rpc(ctx context.Context, info *tmux.SessionInfo, method string, args, result any) error {
	dir, err := runtimeDir(s.Client.Socket, info.ID)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "rpc.sock")
	conn, err := net.DialTimeout("unix", path, 100*time.Millisecond)
	if err != nil {
		unlock, err := lockFile(ctx, filepath.Join(dir, "startup.lock"))
		if err != nil {
			return err
		}
		defer unlock()
		conn, err = net.DialTimeout("unix", path, 100*time.Millisecond)
		if err != nil {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			log, err := os.OpenFile(filepath.Join(dir, "controller.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
			if err != nil {
				return err
			}
			cmd := exec.Command(exe, "__taimux-runtime", "controller", s.Client.Socket, info.Name, info.ID, s.Client.Binary)
			cmd.Stdout, cmd.Stderr = log, log
			cmd.SysProcAttr = &unix.SysProcAttr{Setsid: true}
			err = cmd.Start()
			log.Close()
			if err != nil {
				return err
			}
			go func() { _ = cmd.Wait() }()
			deadline := time.Now().Add(4 * time.Second)
			for {
				conn, err = net.DialTimeout("unix", path, 100*time.Millisecond)
				if err == nil {
					break
				}
				if time.Now().After(deadline) {
					return fmt.Errorf("controller startup failed; inspect %s", filepath.Join(dir, "controller.log"))
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(10 * time.Millisecond):
				}
			}
		}
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	data, err := json.Marshal(args)
	if err != nil {
		return err
	}
	request := rpcRequest{Method: method, SessionID: info.ID, Args: data}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if len(body) > maxRPCRequest {
		return invalid("request", "RPC request exceeds 2 MiB")
	}
	if _, err = conn.Write(append(body, '\n')); err != nil {
		return err
	}
	var response rpcResponse
	if err = json.NewDecoder(io.LimitReader(conn, maxRPCResponse+1)).Decode(&response); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if result != nil && len(response.Result) > 0 {
		if err := json.Unmarshal(response.Result, result); err != nil {
			return err
		}
	}
	if response.Error != nil {
		return response.Error
	}
	return nil
}

type controller struct {
	client   *tmux.Client
	info     *tmux.SessionInfo
	dir      string
	mu       sync.Mutex
	active   *jobRecord
	ordinary chan struct{}
	control  chan struct{}
}

func runController(c *tmux.Client, name, id string) error {
	ctx := context.Background()
	c, err := c.Bind(ctx, name)
	if err != nil {
		return err
	}
	info, err := c.Session(ctx, name)
	if err != nil {
		return err
	}
	if info.ID != id {
		return fmt.Errorf("session identity changed")
	}
	dir, err := runtimeDir(c.Socket, id)
	if err != nil {
		return err
	}
	startupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	unlock, err := lockFile(startupCtx, filepath.Join(dir, "owner.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	info, err = c.Session(ctx, name)
	if err != nil || info.ID != id {
		return fmt.Errorf("session identity changed during controller startup")
	}
	path := filepath.Join(dir, "rpc.sock")
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("controller endpoint is not a socket")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer ln.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	owner := &controller{client: c, info: info, dir: dir, ordinary: make(chan struct{}, 16), control: make(chan struct{}, 4)}
	if err := owner.startCollection(ctx); err != nil {
		return err
	}
	if err := owner.reconcile(); err != nil {
		return err
	}
	if err := owner.publish("start", ""); err != nil {
		return err
	}
	go func() {
		ticker := time.NewTicker(30 * time.Millisecond)
		defer ticker.Stop()
		for range ticker.C {
			current, err := c.Session(ctx, name)
			ended := err != nil || current.ID != id
			owner.mu.Lock()
			_ = owner.refreshLocked(ended)
			owner.mu.Unlock()
			if ended {
				ln.Close()
				return
			}
		}
	}()
	capacity := make(chan struct{}, 32)
	var workers sync.WaitGroup
	defer workers.Wait()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return nil
		}
		select {
		case capacity <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		workers.Go(func() {
			defer func() { <-capacity }()
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
			owner.serve(conn)
		})
	}
}

func decodeArgs(raw json.RawMessage, target any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return invalid("arguments", err.Error())
	}
	return nil
}
func (c *controller) serve(conn net.Conn) {
	var req rpcRequest
	dec := json.NewDecoder(io.LimitReader(conn, maxRPCRequest+1))
	dec.DisallowUnknownFields()
	var result any
	err := dec.Decode(&req)
	if err != nil {
		err = invalid("request", err.Error())
	}
	if err == nil && req.SessionID != c.info.ID {
		err = invalid("session_id", "controller identity mismatch")
	}
	if err == nil {
		budget := c.ordinary
		if req.Method == "status" || req.Method == "cancel" || req.Method == "ping" {
			budget = c.control
		}
		select {
		case budget <- struct{}{}:
			result, err = c.dispatch(context.Background(), req)
			<-budget
		default:
			err = &Error{Code: "server_busy", Message: "controller request capacity exhausted"}
		}
	}
	response := rpcResponse{}
	if err != nil {
		converted := applicationError(err)
		if appErr, ok := converted.(*Error); ok {
			response.Error = appErr
		}
	}
	if result != nil {
		response.Result, _ = json.Marshal(result)
	}
	_ = json.NewEncoder(conn).Encode(response)
}
func (c *controller) dispatch(ctx context.Context, req rpcRequest) (any, error) {
	current, err := c.client.Session(ctx, c.info.Name)
	if err != nil || current.ID != c.info.ID {
		return nil, &Error{Code: "session_unavailable", Message: "controller's session ended or changed"}
	}
	if req.Method == "submit" || req.Method == "send" || req.Method == "mouse" {
		if _, err := os.Stat(filepath.Join(c.dir, "jobs", "termination.intent")); err == nil {
			return nil, &Error{Code: "session_terminating", Message: "session termination has been requested"}
		}
	}
	switch req.Method {
	case "ping":
		var empty struct{}
		if err := decodeArgs(req.Args, &empty); err != nil {
			return nil, err
		}
		return map[string]any{"session_id": c.info.ID, "pid": os.Getpid()}, nil
	case "submit":
		var opts SubmitOptions
		if err := decodeArgs(req.Args, &opts); err != nil {
			return nil, err
		}
		return c.submit(ctx, opts)
	case "status", "cancel":
		var opts struct {
			JobID string `json:"job_id"`
		}
		if err := decodeArgs(req.Args, &opts); err != nil {
			return nil, err
		}
		sessionID, _, err := splitJob(opts.JobID)
		if err != nil {
			return nil, err
		}
		if sessionID != c.info.ID {
			return nil, invalid("job_id", "job belongs to a different session")
		}
		if req.Method == "status" {
			return c.status(opts.JobID)
		}
		return c.cancelJob(ctx, opts.JobID)
	case "send":
		var opts tmux.SendOptions
		if err := decodeArgs(req.Args, &opts); err != nil {
			return nil, err
		}
		if opts.Session != c.info.Name {
			return nil, invalid("session", "request targets a different session")
		}
		if err := validateObservation(opts.WaitFor, opts.WaitForNew, opts.WaitForGone, opts.Settle, opts.Timeout, opts.Scrollback); err != nil {
			return nil, err
		}
		if opts.Text != nil && len(opts.Keys) > 0 {
			return nil, invalid("text", "cannot combine literal text and keys")
		}
		if err := ValidateEnterDelay(opts.EnterDelay); err != nil {
			return nil, err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if err := c.refreshLocked(false); err != nil {
			return nil, err
		}
		if c.active != nil && opts.JobID != c.active.ID {
			return nil, &Error{Code: "session_busy", Message: "a job owns this pane", JobID: c.active.ID}
		}
		if c.active == nil && opts.JobID != "" {
			return nil, invalid("job_id", "no matching job owns this pane")
		}
		base, err := c.client.Capture(ctx, tmux.CaptureOptions{Session: opts.Session})
		if err != nil {
			return nil, err
		}
		opts.WaitFor, opts.WaitForNew, opts.WaitForGone = "", "", ""
		opts.Settle, opts.Timeout = 0, 0
		_, err = c.client.Send(ctx, opts)
		if err != nil {
			return nil, applicationError(err)
		}
		if err = c.publish("send", opts.JobID); err != nil {
			return nil, err
		}
		return mutationReply{Baseline: base.Text}, nil
	case "mouse":
		var opts tmux.MouseOptions
		if err := decodeArgs(req.Args, &opts); err != nil {
			return nil, err
		}
		if opts.Session != c.info.Name {
			return nil, invalid("session", "request targets a different session")
		}
		if err := validateObservation(opts.WaitFor, opts.WaitForNew, opts.WaitForGone, opts.Settle, opts.Timeout, opts.Scrollback); err != nil {
			return nil, err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if err := c.refreshLocked(false); err != nil {
			return nil, err
		}
		if c.active != nil && opts.JobID != c.active.ID {
			return nil, &Error{Code: "session_busy", Message: "a job owns this pane", JobID: c.active.ID}
		}
		if c.active == nil && opts.JobID != "" {
			return nil, invalid("job_id", "no matching job owns this pane")
		}
		base, err := c.client.Capture(ctx, tmux.CaptureOptions{Session: opts.Session})
		if err != nil {
			return nil, err
		}
		opts.WaitFor, opts.WaitForNew, opts.WaitForGone = "", "", ""
		opts.Settle, opts.Timeout = 0, 0
		_, err = c.client.Mouse(ctx, opts)
		if err != nil {
			return nil, applicationError(err)
		}
		if err = c.publish("mouse", opts.JobID); err != nil {
			return nil, err
		}
		return mutationReply{Baseline: base.Text}, nil
	default:
		return nil, invalid("method", "unsupported controller operation")
	}
}

type mutationReply struct {
	Baseline string `json:"baseline"`
}
