package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/tmux"
)

func runtimeServer(t *testing.T) *Server {
	t.Helper()
	cfg := config.Default()
	cfg.Tmux.Socket = fmt.Sprintf("taimux-rpc-%d", time.Now().UnixNano())
	c, err := tmux.NewClient("", cfg.Tmux.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.KillAll(context.Background()) })
	s := NewServer(cfg, c)
	if _, err := s.Service.Start(context.Background(), tmux.StartOptions{Name: "dev", WorkDir: t.TempDir(), Command: []string{"/bin/sh"}}); err != nil {
		t.Fatal(err)
	}
	return s
}

type wire struct {
	input  *io.PipeWriter
	output *io.PipeReader
	lines  chan Response
	done   chan error
	mu     sync.Mutex
}

func openWire(t *testing.T, s *Server) *wire {
	t.Helper()
	in, write := io.Pipe()
	read, out := io.Pipe()
	w := &wire{input: write, output: read, lines: make(chan Response, 128), done: make(chan error, 1)}
	go func() { w.done <- s.Serve(context.Background(), in, out); out.Close() }()
	go func() {
		scanner := bufio.NewScanner(read)
		scanner.Buffer(make([]byte, 4096), 8<<20)
		for scanner.Scan() {
			var response Response
			if err := json.Unmarshal(scanner.Bytes(), &response); err != nil {
				t.Errorf("interleaved response: %v", err)
				return
			}
			w.lines <- response
		}
		close(w.lines)
	}()
	t.Cleanup(func() { write.Close(); read.Close() })
	return w
}
func (w *wire) send(t *testing.T, id, method string, params any) {
	t.Helper()
	var raw json.RawMessage
	if id != "" {
		raw = json.RawMessage(id)
	}
	data, _ := json.Marshal(params)
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := json.NewEncoder(w.input).Encode(Request{JSONRPC: "2.0", ID: raw, Method: method, Params: data}); err != nil {
		t.Fatal(err)
	}
}
func (w *wire) receive(t *testing.T, timeout time.Duration) Response {
	t.Helper()
	select {
	case response := <-w.lines:
		return response
	case <-time.After(timeout):
		t.Fatal("MCP response did not arrive")
		return Response{}
	}
}
func TestMCPConcurrentPingCancellationAndShutdown(t *testing.T) {
	s := runtimeServer(t)
	w := openWire(t, s)
	w.send(t, "1", "tools/call", map[string]any{"name": "taimux_wait", "arguments": map[string]any{"name": "dev", "for_ms": 10000}})
	w.send(t, "2", "ping", map[string]any{})
	if response := w.receive(t, time.Second); string(response.ID) != "2" {
		t.Fatalf("ping blocked behind wait: %+v", response)
	}
	w.send(t, "", "notifications/cancelled", map[string]any{"requestId": 1})
	if response := w.receive(t, time.Second); string(response.ID) != "1" {
		t.Fatalf("wrong cancellation target: %+v", response)
	}
	w.send(t, "", "notifications/cancelled", map[string]any{"requestId": "unknown"})
	w.send(t, "3", "ping", map[string]any{})
	if response := w.receive(t, time.Second); string(response.ID) != "3" {
		t.Fatalf("unknown cancellation affected requests: %+v", response)
	}
	w.input.Close()
	select {
	case err := <-w.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not join workers")
	}
}
func TestMCPSaturationKeepsControlCapacity(t *testing.T) {
	s := runtimeServer(t)
	w := openWire(t, s)
	for id := 1; id <= 16; id++ {
		w.send(t, fmt.Sprint(id), "tools/call", map[string]any{"name": "taimux_wait", "arguments": map[string]any{"name": "dev", "for_ms": 20000}})
	}
	w.send(t, "17", "tools/call", map[string]any{"name": "taimux_wait", "arguments": map[string]any{"name": "dev", "for_ms": 20000}})
	response := w.receive(t, 3*time.Second)
	if string(response.ID) != "17" {
		t.Fatalf("ordinary overload was queued: %+v", response)
	}
	data, _ := json.Marshal(response.Result)
	var result CallToolResult
	_ = json.Unmarshal(data, &result)
	if !result.IsError {
		t.Fatalf("ordinary overload not reported: %s", data)
	}
	w.send(t, "18", "ping", map[string]any{})
	if response = w.receive(t, 3*time.Second); string(response.ID) != "18" {
		t.Fatalf("ping was not reserved: %+v", response)
	}
	w.send(t, "19", "tools/call", map[string]any{"name": "taimux_kill", "arguments": map[string]any{"name": "dev"}})
	deadline := time.Now().Add(10 * time.Second)
	found := false
	for remaining := time.Until(deadline); remaining > 0; remaining = time.Until(deadline) {
		response = w.receive(t, remaining)
		if string(response.ID) == "19" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("kill starved behind ordinary requests")
	}
	w.input.Close()
	select {
	case <-w.done:
	case <-time.After(5 * time.Second):
		t.Fatal("saturated shutdown did not join workers")
	}
}
func TestMCPExecObserverCancellationKeepsJob(t *testing.T) {
	s := runtimeServer(t)
	w := openWire(t, s)
	w.send(t, "1", "tools/call", map[string]any{"name": "taimux_job_submit", "arguments": map[string]any{"name": "dev", "command": "printf before; sleep 0.5; printf after"}})
	response := w.receive(t, 3*time.Second)
	data, _ := json.Marshal(response.Result)
	var result CallToolResult
	_ = json.Unmarshal(data, &result)
	if result.IsError || len(result.Content) != 1 {
		t.Fatalf("submit failed: %s", data)
	}
	var job app.Job
	if err := json.Unmarshal([]byte(result.Content[0].Text), &job); err != nil {
		t.Fatal(err)
	}
	w.send(t, "2", "tools/call", map[string]any{"name": "taimux_job_wait", "arguments": map[string]any{"job_id": job.ID, "timeout_ms": 10000}})
	w.send(t, "", "notifications/cancelled", map[string]any{"requestId": 2})
	if response = w.receive(t, time.Second); string(response.ID) != "2" {
		t.Fatalf("wait cancellation blocked: %+v", response)
	}
	w.input.Close()
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
		t.Fatal("MCP disconnect blocked")
	}
	jobPtr, err := s.Service.WaitJob(context.Background(), job.ID, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if jobPtr.State != "completed" {
		t.Fatalf("disconnect killed persistent job: %+v", jobPtr)
	}
}

func TestMCPExecCancellationAndScreenshotFraming(t *testing.T) {
	s := runtimeServer(t)
	w := openWire(t, s)
	w.send(t, "1", "tools/call", map[string]any{"name": "taimux_exec", "arguments": map[string]any{"name": "dev", "command": "sleep 1; printf completed", "timeout_ms": 10000}})
	var id string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		events, _ := s.Service.Events(context.Background(), "dev")
		for _, event := range events {
			if event.Type == "submit" {
				id = event.JobID
			}
		}
		if id != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("exec did not accept a durable job")
	}
	w.send(t, "", "notifications/cancelled", map[string]any{"requestId": 1})
	if response := w.receive(t, 2*time.Second); string(response.ID) != "1" {
		t.Fatalf("wrong exec cancellation response: %+v", response)
	}
	for _, requestID := range []string{"2", "3"} {
		w.send(t, requestID, "tools/call", map[string]any{"name": "taimux_capture", "arguments": map[string]any{"name": "dev", "screenshot": true}})
	}
	seen := map[string]bool{}
	for range 2 {
		response := w.receive(t, 10*time.Second)
		seen[string(response.ID)] = true
		data, _ := json.Marshal(response.Result)
		if !strings.Contains(string(data), "image/png") {
			t.Fatalf("screenshot missing from framed response: %s", data)
		}
	}
	if !seen["2"] || !seen["3"] {
		t.Fatalf("responses interleaved or lost: %+v", seen)
	}
	w.input.Close()
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
		t.Fatal("EOF did not stop observers")
	}
	job, err := s.Service.WaitJob(context.Background(), id, 3*time.Second)
	if err != nil || job.State != "completed" {
		t.Fatalf("cancelled exec observer lost accepted job: %+v %v", job, err)
	}
}

func TestMCPCancelClosesBlockedTransportReader(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	in, writer := io.Pipe()
	out := io.Discard
	done := make(chan error, 1)
	go func() { done <- NewServer(config.Default(), nil).Serve(ctx, in, out) }()
	cancel()
	defer writer.Close()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("unexpected shutdown: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled Serve leaked a blocked reader")
	}
}
