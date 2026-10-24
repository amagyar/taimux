package mcp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/adev/taimux/internal/config"
	"github.com/adev/taimux/internal/render"
	"github.com/adev/taimux/internal/sandbox"
	"github.com/adev/taimux/internal/tmux"
)

// Server implements a Model Context Protocol (MCP) JSON-RPC 2.0 server over stdio.
type Server struct {
	Config config.Config
	Client *tmux.Client
}

// NewServer creates a new MCP Server backed by the given Config and tmux Client.
func NewServer(cfg config.Config, client *tmux.Client) *Server {
	return &Server{
		Config: cfg,
		Client: client,
	}
}

// Request represents a JSON-RPC 2.0 request or notification.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response represents a JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError represents a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ToolDefinition describes an MCP tool exposed by taimux.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ContentBlock represents an MCP tool result content block (text or image).
type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

// CallToolResult is the MCP response payload for `tools/call`.
type CallToolResult struct {
	Content []ContentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

// Serve reads newline-delimited JSON-RPC 2.0 messages from in and writes responses to out.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	// Allow up to 4MB request lines
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req Request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(Response{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &RPCError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}

		// Notifications have no ID and expect no response.
		if len(req.ID) == 0 {
			continue
		}

		resp := s.HandleRequest(ctx, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// HandleRequest processes a single JSON-RPC 2.0 request and returns its Response.
func (s *Server) HandleRequest(ctx context.Context, req Request) Response {
	switch req.Method {
	case "initialize":
		return Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "taimux",
					"version": "0.1.0",
				},
			},
		}
	case "ping":
		return Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}
	case "tools/list":
		return Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": ToolDefinitions(),
			},
		}
	case "tools/call":
		var callParams struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &callParams); err != nil {
			return Response{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: -32602, Message: "invalid tools/call params: " + err.Error()},
			}
		}
		res := s.callTool(ctx, callParams.Name, callParams.Arguments)
		return Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}
	default:
		return Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) CallToolResult {
	switch name {
	case "taimux_start":
		var args struct {
			Name    string `json:"name"`
			Cols    int    `json:"cols"`
			Rows    int    `json:"rows"`
			Command string `json:"command"`
			WorkDir string `json:"workdir"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		cols := args.Cols
		if cols <= 0 {
			cols = s.Config.Viewport.Cols
		}
		rows := args.Rows
		if rows <= 0 {
			rows = s.Config.Viewport.Rows
		}
		wd := args.WorkDir
		if wd == "" {
			wd, _ = os.Getwd()
		}
		var cmdSlice []string
		if strings.TrimSpace(args.Command) != "" {
			cmdSlice = []string{"/bin/sh", "-c", args.Command}
		}
		policy := sandbox.PolicyFromConfig(s.Config.Sandbox, wd)
		info, err := s.Client.Start(ctx, tmux.StartOptions{
			Name:          args.Name,
			Cols:          cols,
			Rows:          rows,
			WorkDir:       wd,
			Command:       cmdSlice,
			SandboxPolicy: policy,
		})
		if err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(info, false)

	case "taimux_list":
		sessions, err := s.Client.List(ctx)
		if err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(sessions, false)

	case "taimux_kill":
		var args struct {
			Name string `json:"name"`
			All  bool   `json:"all"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return errorToolResult(err)
			}
		}
		if args.All {
			if err := s.Client.KillAll(ctx); err != nil {
				return errorToolResult(err)
			}
			return jsonTextToolResult(map[string]any{"killed": "all"}, false)
		}
		if err := s.Client.Kill(ctx, args.Name); err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(map[string]any{"killed": args.Name}, false)

	case "taimux_exec":
		var args struct {
			Name          string `json:"name"`
			Command       string `json:"command"`
			TimeoutMs     int    `json:"timeout_ms"`
			KillOnTimeout bool   `json:"kill_on_timeout"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		timeout := 30 * time.Second
		if args.TimeoutMs > 0 {
			timeout = time.Duration(args.TimeoutMs) * time.Millisecond
		}
		res, err := s.Client.Exec(ctx, tmux.ExecOptions{
			Session:       args.Name,
			Command:       args.Command,
			Timeout:       timeout,
			KillOnTimeout: args.KillOnTimeout,
		})
		if err != nil && res == nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(res, err != nil || res.ExitCode != 0)

	case "taimux_send":
		var args struct {
			Name       string   `json:"name"`
			Keys       []string `json:"keys"`
			Enter      bool     `json:"enter"`
			SettleMs   int      `json:"settle_ms"`
			WaitFor    string   `json:"wait_for"`
			TimeoutMs  int      `json:"timeout_ms"`
			Screenshot bool     `json:"screenshot"`
			Ruler      bool     `json:"ruler"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		timeout := 10 * time.Second
		if args.TimeoutMs > 0 {
			timeout = time.Duration(args.TimeoutMs) * time.Millisecond
		}
		res, err := s.Client.Send(ctx, tmux.SendOptions{
			Session: args.Name,
			Keys:    args.Keys,
			Enter:   args.Enter,
			Settle:  time.Duration(args.SettleMs) * time.Millisecond,
			WaitFor: args.WaitFor,
			Timeout: timeout,
		})
		if err != nil && res == nil {
			return errorToolResult(err)
		}
		return s.buildCaptureToolResult(res, args.Screenshot, args.Ruler, err != nil)

	case "taimux_capture":
		var args struct {
			Name       string `json:"name"`
			SettleMs   int    `json:"settle_ms"`
			WaitFor    string `json:"wait_for"`
			TimeoutMs  int    `json:"timeout_ms"`
			Screenshot bool   `json:"screenshot"`
			Ruler      bool   `json:"ruler"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		timeout := 10 * time.Second
		if args.TimeoutMs > 0 {
			timeout = time.Duration(args.TimeoutMs) * time.Millisecond
		}
		res, err := s.Client.Capture(ctx, tmux.CaptureOptions{
			Session:     args.Name,
			IncludeANSI: args.Screenshot,
			Settle:      time.Duration(args.SettleMs) * time.Millisecond,
			WaitFor:     args.WaitFor,
			Timeout:     timeout,
		})
		if err != nil && res == nil {
			return errorToolResult(err)
		}
		return s.buildCaptureToolResult(res, args.Screenshot, args.Ruler, err != nil)

	default:
		return errorToolResult(fmt.Errorf("unknown tool %q", name))
	}
}

func (s *Server) buildCaptureToolResult(res *tmux.CaptureResult, includeScreenshot bool, ruler bool, isErr bool) CallToolResult {
	data, _ := json.MarshalIndent(res, "", "  ")
	blocks := []ContentBlock{
		{
			Type: "text",
			Text: string(data),
		},
	}

	if includeScreenshot && res != nil {
		ansiText := res.ANSI
		if ansiText == "" {
			ansiText = res.Text
		}
		useRuler := s.Config.Screenshot.Ruler || ruler
		pngBytes, err := render.RenderPNG(render.RasterOptions{
			Session:       res.Session,
			ANSI:          ansiText,
			Cols:          res.Cols,
			Rows:          res.Rows,
			CursorX:       res.CursorX,
			CursorY:       res.CursorY,
			CursorVisible: res.CursorVisible,
			ShowCursor:    s.Config.Screenshot.ShowCursor,
			Ruler:         useRuler,
			Font:          s.Config.Screenshot.Font,
			FontSize:      s.Config.Screenshot.FontSize,
			Theme:         s.Config.Screenshot.Theme,
			OutputDir:     s.Config.Screenshot.OutputDir,
		})
		if err == nil {
			blocks = append(blocks, ContentBlock{
				Type:     "image",
				Data:     base64.StdEncoding.EncodeToString(pngBytes),
				MimeType: "image/png",
			})
		}
	}

	return CallToolResult{
		Content: blocks,
		IsError: isErr,
	}
}

func jsonTextToolResult(v any, isErr bool) CallToolResult {
	data, _ := json.MarshalIndent(v, "", "  ")
	return CallToolResult{
		Content: []ContentBlock{
			{
				Type: "text",
				Text: string(data),
			},
		},
		IsError: isErr,
	}
}

func errorToolResult(err error) CallToolResult {
	return CallToolResult{
		Content: []ContentBlock{
			{
				Type: "text",
				Text: err.Error(),
			},
		},
		IsError: true,
	}
}

// ToolDefinitions returns the MCP tool definitions for taimux.
func ToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "taimux_start",
			Description: "Start a new isolated taimux terminal session with locked manual viewport dimensions.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":    map[string]any{"type": "string", "description": "Unique session name"},
					"cols":    map[string]any{"type": "integer", "description": "Viewport width in columns (default 120)"},
					"rows":    map[string]any{"type": "integer", "description": "Viewport height in rows (default 36)"},
					"command": map[string]any{"type": "string", "description": "Optional initial command to run"},
					"workdir": map[string]any{"type": "string", "description": "Optional working directory"},
				},
				"required": []string{"name"},
			},
		},
		{
			Name:        "taimux_list",
			Description: "List active taimux terminal sessions.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "taimux_kill",
			Description: "Terminate a specific taimux session or all sessions.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"type": "string", "description": "Session name to kill"},
					"all":  map[string]any{"type": "boolean", "description": "Kill all sessions on the taimux socket"},
				},
			},
		},
		{
			Name:        "taimux_exec",
			Description: "Execute a synchronous shell command inside the session's stateful shell and return isolated output and exit code.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":            map[string]any{"type": "string", "description": "Target session name"},
					"command":         map[string]any{"type": "string", "description": "Shell command to execute"},
					"timeout_ms":      map[string]any{"type": "integer", "description": "Timeout in milliseconds (default 30000)"},
					"kill_on_timeout": map[string]any{"type": "boolean", "description": "Send Ctrl+C if command times out"},
				},
				"required": []string{"name", "command"},
			},
		},
		{
			Name:        "taimux_send",
			Description: "Send interactive keystrokes to a TUI/REPL session and wait for screen settle or regex match.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":       map[string]any{"type": "string", "description": "Target session name"},
					"keys":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Keys or text to send"},
					"enter":      map[string]any{"type": "boolean", "description": "Append Enter key"},
					"settle_ms":  map[string]any{"type": "integer", "description": "Wait for screen to remain unchanged for N ms"},
					"wait_for":   map[string]any{"type": "string", "description": "Regex pattern to wait for"},
					"timeout_ms": map[string]any{"type": "integer", "description": "Timeout in milliseconds"},
					"screenshot": map[string]any{"type": "boolean", "description": "Include an image/png screenshot content block"},
					"ruler":      map[string]any{"type": "boolean", "description": "Draw row/column coordinate ruler on the screenshot"},
				},
				"required": []string{"name", "keys"},
			},
		},
		{
			Name:        "taimux_capture",
			Description: "Capture the current visible viewport text, cursor coordinates, metadata, and optional PNG screenshot.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":       map[string]any{"type": "string", "description": "Target session name"},
					"settle_ms":  map[string]any{"type": "integer", "description": "Wait for screen to remain unchanged for N ms"},
					"wait_for":   map[string]any{"type": "string", "description": "Regex pattern to wait for"},
					"timeout_ms": map[string]any{"type": "integer", "description": "Timeout in milliseconds"},
					"screenshot": map[string]any{"type": "boolean", "description": "Include an image/png screenshot content block"},
					"ruler":      map[string]any{"type": "boolean", "description": "Draw row/column coordinate ruler on the screenshot"},
				},
				"required": []string{"name"},
			},
		},
	}
}
