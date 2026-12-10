package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"

	"github.com/amagyar/taimux/internal/app"
)

// Serve owns closable input transports for the duration of this call. EOF and
// cancellation release observers; accepted jobs belong to persistent controllers.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopClose := context.AfterFunc(serveCtx, func() {
		if closer, ok := in.(io.Closer); ok {
			_ = closer.Close()
		}
	})
	defer stopClose()
	ordinary, control := make(chan struct{}, 16), make(chan struct{}, 4)
	var workers sync.WaitGroup
	var writeMu, inflightMu sync.Mutex
	inflight := make(map[string]context.CancelFunc)
	writeErrors := make(chan error, 1)
	enc := json.NewEncoder(out)
	write := func(response Response) {
		writeMu.Lock()
		err := enc.Encode(response)
		writeMu.Unlock()
		if err != nil {
			select {
			case writeErrors <- err:
			default:
			}
			cancel()
		}
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req Request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			write(Response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &RPCError{Code: -32700, Message: "parse error: " + err.Error()}})
			continue
		}
		if len(req.ID) == 0 {
			if req.Method == "notifications/cancelled" {
				var args struct {
					RequestID json.RawMessage `json:"requestId"`
				}
				if json.Unmarshal(req.Params, &args) == nil {
					inflightMu.Lock()
					stop := inflight[string(args.RequestID)]
					if stop != nil {
						stop()
					}
					inflightMu.Unlock()
				}
			}
			continue
		}
		if req.Method != "tools/call" {
			write(s.HandleRequest(serveCtx, req))
			continue
		}
		var call struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(req.Params, &call)
		budget := ordinary
		switch call.Name {
		case "taimux_kill", "taimux_job_status", "taimux_job_cancel":
			budget = control
		}
		select {
		case budget <- struct{}{}:
		default:
			write(Response{JSONRPC: "2.0", ID: req.ID, Result: errorToolResult(&app.Error{Code: "server_busy", Message: "request capacity exhausted; retry after an active observation completes"})})
			continue
		}
		requestCtx, stop := context.WithCancel(serveCtx)
		key := string(req.ID)
		inflightMu.Lock()
		if _, exists := inflight[key]; exists {
			inflightMu.Unlock()
			stop()
			<-budget
			write(Response{JSONRPC: "2.0", ID: req.ID, Error: &RPCError{Code: -32600, Message: "request ID is already active"}})
			continue
		}
		inflight[key] = stop
		inflightMu.Unlock()
		workers.Go(func() {
			defer func() { stop(); inflightMu.Lock(); delete(inflight, key); inflightMu.Unlock(); <-budget }()
			response := s.HandleRequest(requestCtx, req)
			write(response)
		})
	}
	scanErr := scanner.Err()
	cancel()
	workers.Wait()
	select {
	case err := <-writeErrors:
		return err
	default:
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return scanErr
}
