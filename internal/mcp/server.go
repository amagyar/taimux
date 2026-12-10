package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/config"
	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/sandbox"
	"github.com/amagyar/taimux/internal/tmux"
	"github.com/amagyar/taimux/internal/version"
)

// Server implements a Model Context Protocol (MCP) JSON-RPC 2.0 server over stdio.
type Server struct {
	Config  config.Config
	Client  *tmux.Client
	Service *app.Service
}

// NewServer creates a new MCP Server backed by the given Config and tmux Client.
func NewServer(cfg config.Config, client *tmux.Client) *Server {
	return &Server{
		Config:  cfg,
		Client:  client,
		Service: app.NewWithConfig(client, cfg),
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
					"version": version.Version,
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
	if err := s.validateTool(ctx, name, rawArgs); err != nil {
		return errorToolResult(err)
	}
	switch name {
	case "taimux_start":
		var args struct {
			Name        string `json:"name"`
			Cols        *int   `json:"cols"`
			Rows        *int   `json:"rows"`
			Command     string `json:"command"`
			WorkDir     string `json:"workdir"`
			Keep        bool   `json:"keep"`
			Sandbox     *bool  `json:"sandbox"`
			Containment string `json:"containment"`
			Engine      string `json:"engine"`
			Image       string `json:"image"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		cols := s.Config.Viewport.Cols
		if args.Cols != nil {
			if *args.Cols < app.MinViewportCols || *args.Cols > app.MaxViewportCols {
				return errorToolResult(&app.Error{Code: "invalid_argument", Message: fmt.Sprintf("cols: must be between %d and %d", app.MinViewportCols, app.MaxViewportCols)})
			}
			cols = *args.Cols
		}
		rows := s.Config.Viewport.Rows
		if args.Rows != nil {
			if *args.Rows < app.MinViewportRows || *args.Rows > app.MaxViewportRows {
				return errorToolResult(&app.Error{Code: "invalid_argument", Message: fmt.Sprintf("rows: must be between %d and %d", app.MinViewportRows, app.MaxViewportRows)})
			}
			rows = *args.Rows
		}
		wd := args.WorkDir
		if wd == "" {
			wd, _ = os.Getwd()
		}
		var cmdSlice []string
		if strings.TrimSpace(args.Command) != "" {
			cmdSlice = []string{"/bin/sh", "-c", args.Command}
		}
		sbCfg := s.Config.Sandbox
		hostMode := strings.ToLower(strings.TrimSpace(sbCfg.Containment))
		if hostMode == "" {
			hostMode = "native"
		}
		if sbCfg.Enabled && args.Sandbox != nil && !*args.Sandbox {
			return errorToolResult(&app.Error{Code: "policy_violation", Message: "sandbox: MCP tool calls cannot disable host-enabled sandboxing"})
		}
		if reqMode := strings.ToLower(strings.TrimSpace(args.Containment)); reqMode != "" {
			if sbCfg.Enabled && hostMode == "full" && reqMode == "native" {
				return errorToolResult(&app.Error{Code: "policy_violation", Message: "containment: MCP tool calls cannot downgrade host containment from full to native"})
			}
			sbCfg.Containment = reqMode
		}
		if strings.TrimSpace(args.Image) != "" {
			if !s.Config.MCP.AllowImageOverride {
				return errorToolResult(&app.Error{Code: "policy_violation", Message: "image: container image override requires host mcp.allow_image_override: true"})
			}
			sbCfg.Image = strings.TrimSpace(args.Image)
		}
		if args.Sandbox != nil {
			sbCfg.Enabled = *args.Sandbox
		}
		if strings.TrimSpace(args.Engine) != "" {
			sbCfg.Engine = strings.TrimSpace(args.Engine)
		}
		policy := sandbox.PolicyFromConfig(sbCfg, wd)
		info, err := s.Service.Start(ctx, tmux.StartOptions{
			Name:           args.Name,
			Cols:           cols,
			Rows:           rows,
			WorkDir:        wd,
			Command:        cmdSlice,
			Keep:           args.Keep,
			RequireWatcher: s.Config.MCP.RequireWatcher,
			SandboxPolicy:  policy,
		})
		if err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(info, false)

	case "taimux_list":
		sessions, err := s.Service.List(ctx)
		if err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(sessions, false)

	case "taimux_resize":
		var args struct {
			Name string `json:"name"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		info, err := s.Service.Resize(ctx, args.Name, args.Cols, args.Rows)
		if err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(info, false)

	case "taimux_kill":
		var args struct {
			Name string `json:"name"`
			All  bool   `json:"all"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		if args.All {
			if !s.Config.MCP.AllowKillAll {
				return errorToolResult(&app.Error{Code: "policy_violation", Message: "all: namespace-wide kill via MCP requires host mcp.allow_kill_all: true"})
			}
			if err := s.Service.KillAll(ctx); err != nil {
				return errorToolResult(err)
			}
			return jsonTextToolResult(map[string]any{"killed": "all"}, false)
		}
		if err := s.Service.Kill(ctx, args.Name); err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(map[string]any{"killed": args.Name}, false)

	case "taimux_job_submit":
		var args struct {
			Name    string `json:"name"`
			Command string `json:"command"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		result, err := s.Service.Submit(ctx, app.SubmitOptions{Session: args.Name, Command: args.Command})
		if err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(result, false)
	case "taimux_job_status", "taimux_job_output", "taimux_job_wait", "taimux_job_cancel":
		var args struct {
			JobID     string `json:"job_id"`
			Offset    int64  `json:"offset"`
			Limit     int    `json:"limit"`
			TimeoutMs *int   `json:"timeout_ms"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		var result any
		var err error
		switch name {
		case "taimux_job_status":
			result, err = s.Service.Status(ctx, args.JobID)
		case "taimux_job_output":
			result, err = s.Service.Output(ctx, args.JobID, app.OutputOptions{Offset: args.Offset, Limit: args.Limit})
		case "taimux_job_wait":
			timeout := 30 * time.Second
			if args.TimeoutMs != nil {
				timeout = time.Duration(*args.TimeoutMs) * time.Millisecond
			}
			result, err = s.Service.WaitJob(ctx, args.JobID, timeout)
		case "taimux_job_cancel":
			result, err = s.Service.Cancel(ctx, args.JobID)
		}
		if err != nil {
			return errorToolResult(err)
		}
		return jsonTextToolResult(result, false)
	case "taimux_exec":
		var args struct {
			Name          string `json:"name"`
			Command       string `json:"command"`
			TimeoutMs     int    `json:"timeout_ms"`
			KillOnTimeout bool   `json:"kill_on_timeout"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		timeout := 30 * time.Second
		if args.TimeoutMs > 0 {
			timeout = time.Duration(args.TimeoutMs) * time.Millisecond
		}
		res, err := s.Service.Exec(ctx, tmux.ExecOptions{
			Session:       args.Name,
			Command:       args.Command,
			Timeout:       timeout,
			KillOnTimeout: args.KillOnTimeout,
		})
		if err != nil && res == nil {
			return errorToolResult(err)
		}
		if err != nil {
			return CallToolResult{
				Content: []ContentBlock{
					{Type: "text", Text: string(marshalJSONNoHTML(res))},
					errorContentBlock(err),
				},
				IsError: true,
			}
		}
		return jsonTextToolResult(res, res.ExitCode != 0)

	case "taimux_send":
		var args struct {
			Name       string   `json:"name"`
			Keys       []string `json:"keys"`
			Text       *string  `json:"text"`
			JobID      string   `json:"job_id"`
			Enter      bool     `json:"enter"`
			EnterDelay string   `json:"enter_delay"`
			SettleMs    int      `json:"settle_ms"`
			WaitFor     string   `json:"wait_for"`
			WaitForNew  string   `json:"wait_for_new"`
			WaitForGone string   `json:"wait_for_gone"`
			TimeoutMs  int      `json:"timeout_ms"`
			Scrollback int      `json:"scrollback"`
			Styles     bool     `json:"styles"`
			MaxBytes   int      `json:"max_bytes"`
			Screenshot bool     `json:"screenshot"`
			Ruler      bool     `json:"ruler"`
			Region     string   `json:"region"`
			Scale      float64  `json:"scale"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		timeout := 10 * time.Second
		if args.TimeoutMs > 0 {
			timeout = time.Duration(args.TimeoutMs) * time.Millisecond
		}
		var enterDelay time.Duration
		if strings.TrimSpace(args.EnterDelay) != "" {
			parsed, err := time.ParseDuration(strings.TrimSpace(args.EnterDelay))
			if err != nil {
				return errorToolResult(&app.Error{Code: "invalid_argument", Message: fmt.Sprintf("enter_delay: invalid duration %q: %v", args.EnterDelay, err)})
			}
			enterDelay = parsed
		}
		res, err := s.Service.Send(ctx, tmux.SendOptions{
			Session:     args.Name,
			Keys:        args.Keys,
			Text:        args.Text,
			JobID:       args.JobID,
			Enter:       args.Enter,
			EnterDelay:  enterDelay,
			Settle:      time.Duration(args.SettleMs) * time.Millisecond,
			WaitFor:     args.WaitFor,
			WaitForNew:  args.WaitForNew,
			WaitForGone: args.WaitForGone,
			Timeout:     timeout,
			Scrollback:  args.Scrollback,
			Styles:      args.Styles,
			MaxBytes:    args.MaxBytes,
		})
		if err != nil && res == nil {
			return errorToolResult(err)
		}
		return s.buildCaptureToolResult(res, args.Screenshot, args.Ruler, args.Region, args.Scale, err)

	case "taimux_mouse":
		var args struct {
			Name            string  `json:"name"`
			Action          string  `json:"action"`
			JobID           string  `json:"job_id"`
			Button          string  `json:"button"`
			Col             *int    `json:"col"`
			Row             *int    `json:"row"`
			Match           string  `json:"match"`
			MatchIndex      int     `json:"match_index"`
			OffsetCol       int     `json:"offset_col"`
			OffsetRow       int     `json:"offset_row"`
			ToCol           *int    `json:"to_col"`
			ToRow           *int    `json:"to_row"`
			ScrollDirection string  `json:"scroll_direction"`
			ScrollLines     int     `json:"scroll_lines"`
			SettleMs        int     `json:"settle_ms"`
			WaitFor         string  `json:"wait_for"`
			WaitForNew      string  `json:"wait_for_new"`
			WaitForGone     string  `json:"wait_for_gone"`
			TimeoutMs       int     `json:"timeout_ms"`
			Scrollback      int     `json:"scrollback"`
			Styles          bool    `json:"styles"`
			MaxBytes        int     `json:"max_bytes"`
			Screenshot      bool    `json:"screenshot"`
			Ruler           bool    `json:"ruler"`
			Region          string  `json:"region"`
			Scale           float64 `json:"scale"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		timeout := 10 * time.Second
		if args.TimeoutMs > 0 {
			timeout = time.Duration(args.TimeoutMs) * time.Millisecond
		}
		var col, row, toCol, toRow int
		if args.Col != nil {
			col = *args.Col
		}
		if args.Row != nil {
			row = *args.Row
		}
		if args.Action == string(tmux.MouseActionDrag) && (args.ToCol == nil || args.ToRow == nil) {
			return errorToolResult(&app.Error{Code: "invalid_argument", Message: "drag: to_col and to_row are required when action is \"drag\""})
		}
		if args.ToCol != nil {
			toCol = *args.ToCol
		}
		if args.ToRow != nil {
			toRow = *args.ToRow
		}
		res, err := s.Service.Mouse(ctx, tmux.MouseOptions{
			Session:         args.Name,
			Action:          tmux.MouseAction(args.Action),
			JobID:           args.JobID,
			Button:          tmux.MouseButton(args.Button),
			Col:             col,
			Row:             row,
			Match:           args.Match,
			MatchIndex:      args.MatchIndex,
			OffsetCol:       args.OffsetCol,
			OffsetRow:       args.OffsetRow,
			ToCol:           toCol,
			ToRow:           toRow,
			ScrollDirection: tmux.ScrollDirection(args.ScrollDirection),
			ScrollLines:     args.ScrollLines,
			Settle:          time.Duration(args.SettleMs) * time.Millisecond,
			WaitFor:         args.WaitFor,
			WaitForNew:      args.WaitForNew,
			WaitForGone:     args.WaitForGone,
			Timeout:         timeout,
			Scrollback:      args.Scrollback,
			Styles:          args.Styles,
			MaxBytes:        args.MaxBytes,
		})
		if err != nil && res == nil {
			return errorToolResult(err)
		}
		return s.buildCaptureToolResult(res, args.Screenshot, args.Ruler, args.Region, args.Scale, err)

	case "taimux_wait":
		var args struct {
			Name       string  `json:"name"`
			ForMs      int     `json:"for_ms"`
			SettleMs    int     `json:"settle_ms"`
			WaitFor     string  `json:"wait_for"`
			WaitForNew  string  `json:"wait_for_new"`
			WaitForGone string  `json:"wait_for_gone"`
			TimeoutMs  int     `json:"timeout_ms"`
			Scrollback int     `json:"scrollback"`
			Styles     bool    `json:"styles"`
			MaxBytes   int     `json:"max_bytes"`
			Screenshot bool    `json:"screenshot"`
			Ruler      bool    `json:"ruler"`
			Region     string  `json:"region"`
			Scale      float64 `json:"scale"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		timeout := 10 * time.Second
		if args.TimeoutMs > 0 {
			timeout = time.Duration(args.TimeoutMs) * time.Millisecond
		}
		res, err := s.Service.Wait(ctx, tmux.WaitOptions{
			Session:     args.Name,
			For:         time.Duration(args.ForMs) * time.Millisecond,
			Settle:      time.Duration(args.SettleMs) * time.Millisecond,
			WaitFor:     args.WaitFor,
			WaitForNew:  args.WaitForNew,
			WaitForGone: args.WaitForGone,
			Timeout:     timeout,
			Scrollback:  args.Scrollback,
			Styles:      args.Styles,
			MaxBytes:    args.MaxBytes,
		})
		if err != nil && res == nil {
			return errorToolResult(err)
		}
		return s.buildCaptureToolResult(res, args.Screenshot, args.Ruler, args.Region, args.Scale, err)

	case "taimux_capture":
		var args struct {
			Name       string  `json:"name"`
			SettleMs    int     `json:"settle_ms"`
			WaitFor     string  `json:"wait_for"`
			WaitForNew  string  `json:"wait_for_new"`
			WaitForGone string  `json:"wait_for_gone"`
			TimeoutMs  int     `json:"timeout_ms"`
			Scrollback int     `json:"scrollback"`
			Styles     bool    `json:"styles"`
			MaxBytes   int     `json:"max_bytes"`
			Cursor     string  `json:"cursor"`
			Screenshot  bool    `json:"screenshot"`
			Ruler       bool    `json:"ruler"`
			Region      string  `json:"region"`
			Trim        bool    `json:"trim"`
			Scale       float64 `json:"scale"`
		}
		if err := unmarshalArgs(rawArgs, &args); err != nil {
			return errorToolResult(err)
		}
		timeout := 10 * time.Second
		if args.TimeoutMs > 0 {
			timeout = time.Duration(args.TimeoutMs) * time.Millisecond
		}
		res, err := s.Service.Capture(ctx, tmux.CaptureOptions{
			Session:     args.Name,
			IncludeANSI: args.Screenshot || args.Styles,
			Settle:      time.Duration(args.SettleMs) * time.Millisecond,
			WaitFor:     args.WaitFor,
			WaitForNew:  args.WaitForNew,
			WaitForGone: args.WaitForGone,
			Timeout:     timeout,
			Scrollback:  args.Scrollback,
			Styles:      args.Styles,
			MaxBytes:    args.MaxBytes,
			Cursor:      args.Cursor,
			Region:      args.Region,
			Trim:        args.Trim,
		})
		if err != nil && res == nil {
			return errorToolResult(err)
		}
		return s.buildCaptureToolResult(res, args.Screenshot, args.Ruler, args.Region, args.Scale, err)

	default:
		return errorToolResult(fmt.Errorf("unknown tool %q", name))
	}
}

func marshalJSONNoHTML(v any) []byte {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return []byte(strings.TrimRight(buf.String(), "\n"))
}

func (s *Server) buildCaptureToolResult(res *tmux.CaptureResult, includeScreenshot bool, ruler bool, regionSpec string, scale float64, callErr error) CallToolResult {
	var pngBytes []byte
	if includeScreenshot && res != nil {
		if err := app.ValidateScreenshot(regionSpec, scale, s.Config.Screenshot.FontSize, res.Cols, res.Rows, s.Config.Screenshot.Ruler || ruler); err != nil {
			return errorToolResult(err)
		}
		reg, err := render.ParseCropRegion(regionSpec)
		if err != nil {
			return errorToolResult(err)
		}
		ansiText := res.ANSI
		if ansiText == "" {
			ansiText = res.Text
		}
		useRuler := s.Config.Screenshot.Ruler || ruler
		rasterOpts := render.RasterOptions{
			Session:       res.Session,
			ANSI:          ansiText,
			Cols:          res.Cols,
			Rows:          res.Rows,
			CursorX:       res.CursorX,
			CursorY:       res.CursorY,
			CursorVisible: res.CursorVisible,
			ShowCursor:    s.Config.Screenshot.ShowCursor,
			Ruler:         useRuler,
			Region:        reg,
			Scale:         scale,
			Font:          s.Config.Screenshot.Font,
			FontSize:      s.Config.Screenshot.FontSize,
			Theme:         s.Config.Screenshot.Theme,
			OutputDir:     s.Config.Screenshot.OutputDir,
		}
		img := render.Rasterize(rasterOpts)
		res.ScreenshotWidth = img.Bounds().Dx()
		res.ScreenshotHeight = img.Bounds().Dy()
		encoded, err := render.EncodePNG(img)
		if err != nil {
			return errorToolResult(&app.Error{Code: "screenshot_encode_failed", Message: err.Error(), Cause: err})
		}
		pngBytes = encoded
	}

	data := marshalJSONNoHTML(res)
	blocks := []ContentBlock{
		{
			Type: "text",
			Text: string(data),
		},
	}
	if len(pngBytes) > 0 {
		blocks = append(blocks, ContentBlock{
			Type:     "image",
			Data:     base64.StdEncoding.EncodeToString(pngBytes),
			MimeType: "image/png",
		})
	}
	if callErr != nil {
		blocks = append(blocks, errorContentBlock(callErr))
	}

	return CallToolResult{
		Content: blocks,
		IsError: callErr != nil,
	}
}

func unmarshalArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return &app.Error{Code: "invalid_argument", Message: "arguments: " + err.Error()}
	}
	return nil
}

func errorContentBlock(err error) ContentBlock {
	var appErr *app.Error
	if errors.As(err, &appErr) {
		return ContentBlock{Type: "text", Text: string(marshalJSONNoHTML(appErr))}
	}
	return ContentBlock{
		Type: "text",
		Text: string(marshalJSONNoHTML(&app.Error{Code: "internal_error", Message: err.Error()})),
	}
}

func jsonTextToolResult(v any, isErr bool) CallToolResult {
	data := marshalJSONNoHTML(v)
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
	var appErr *app.Error
	if errors.As(err, &appErr) {
		return jsonTextToolResult(appErr, true)
	}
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
	definitions := []ToolDefinition{
		{
			Name:        "taimux_start",
			Description: "Start a new isolated taimux terminal session with locked manual viewport dimensions.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":        map[string]any{"type": "string", "description": "Unique session name"},
					"cols":        map[string]any{"type": "integer", "minimum": app.MinViewportCols, "maximum": app.MaxViewportCols, "description": "Viewport width in columns (1..1000, default 120)"},
					"rows":        map[string]any{"type": "integer", "minimum": app.MinViewportRows, "maximum": app.MaxViewportRows, "description": "Viewport height in rows (1..500, default 36)"},
					"command":     map[string]any{"type": "string", "description": "Optional initial command to run"},
					"workdir":     map[string]any{"type": "string", "description": "Optional working directory"},
					"keep":        map[string]any{"type": "boolean", "description": "Keep pane open after foreground process exits (tmux remain-on-exit) so final screen and exit code remain inspectable"},
					"sandbox":     map[string]any{"type": "boolean", "description": "Override sandboxing enabled state (cannot disable host-enabled sandboxing)"},
					"containment": map[string]any{"type": "string", "enum": []string{"native", "full"}, "description": "Session containment mode (native default, or full container-backed containment requiring sandbox: true; cannot downgrade host full to native)"},
					"engine":      map[string]any{"type": "string", "enum": []string{"auto", "podman", "docker"}, "description": "Container engine selector for full containment (auto, podman, docker)"},
					"image":       map[string]any{"type": "string", "description": "Optional Linux OCI image for full containment (requires host mcp.allow_image_override: true)"},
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
			Name:        "taimux_resize",
			Description: "Resize an active session's locked manual viewport dimensions while keeping window-size manual.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"type": "string", "description": "Target session name"},
					"cols": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000, "description": "New viewport width in columns (1..1000)"},
					"rows": map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "description": "New viewport height in rows (1..500)"},
				},
				"required": []string{"name", "cols", "rows"},
			},
		},
		{
			Name:        "taimux_kill",
			Description: "Terminate a specific taimux session or all sessions.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"type": "string", "description": "Session name to kill"},
					"all":  map[string]any{"type": "boolean", "description": "Kill all sessions on the taimux socket (requires host mcp.allow_kill_all: true)"},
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
			Description: "Send interactive tmux key names or literal text (with optional enter/enter_delay) to a TUI/REPL session and wait for settle, wait_for, wait_for_new, or wait_for_gone.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":          map[string]any{"type": "string", "description": "Target session name"},
					"keys":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "tmux key names to send (e.g. Enter, Escape, C-c, Up, Down, Tab); mutually exclusive with text"},
					"enter":         map[string]any{"type": "boolean", "description": "Append Enter key"},
					"enter_delay":   map[string]any{"type": "string", "description": "Optional Go duration pause between payload and Enter (e.g. \"300ms\")"},
					"settle_ms":     map[string]any{"type": "integer", "description": "Wait for screen to remain unchanged for N ms (after first non-blank frame)"},
					"wait_for":      map[string]any{"type": "string", "description": "Regex pattern to wait for"},
					"wait_for_new":  map[string]any{"type": "string", "description": "Regex pattern to wait for a newly appearing match beyond pre-send baseline"},
					"wait_for_gone": map[string]any{"type": "string", "description": "Regex pattern to wait until it disappears from the viewport"},
					"timeout_ms":    map[string]any{"type": "integer", "description": "Timeout in milliseconds (default 10000)"},
					"scrollback":   map[string]any{"type": "integer", "description": "Include N lines of scrollback history above viewport"},
					"styles":       map[string]any{"type": "boolean", "description": "Include non-default ANSI style spans in metadata"},
					"screenshot":   map[string]any{"type": "boolean", "description": "Include an image/png screenshot content block"},
					"ruler":        map[string]any{"type": "boolean", "description": "Draw row/column coordinate ruler on the screenshot"},
					"region":       map[string]any{"type": "string", "description": "Crop screenshot to 0-based cell region col,row,w,h (e.g. 10,5,40,12)"},
					"scale":        map[string]any{"type": "number", "description": "Scale screenshot image dimensions by factor"},
				},
				"required": []string{"name", "keys"},
			},
		},
		{
			Name:        "taimux_mouse",
			Description: "Perform an SGR 1006 mouse action (click, double_click, drag, or scroll) at 0-based (col, row) coordinates or by visible viewport regex match, and wait for settle or regex conditions.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":             map[string]any{"type": "string", "description": "Target session name"},
					"action":           map[string]any{"type": "string", "enum": []string{"click", "double_click", "drag", "scroll"}, "description": "Mouse action (default click)"},
					"button":           map[string]any{"type": "string", "enum": []string{"left", "middle", "right"}, "description": "Mouse button (default left)"},
					"col":              map[string]any{"type": "integer", "minimum": 0, "description": "0-based column coordinate from --ruler (mutually exclusive with match)"},
					"row":              map[string]any{"type": "integer", "minimum": 0, "description": "0-based row coordinate from --ruler (mutually exclusive with match)"},
					"match":            map[string]any{"type": "string", "description": "Regex pattern to locate and click in the visible viewport (mutually exclusive with col/row)"},
					"match_index":      map[string]any{"type": "integer", "minimum": 0, "description": "0-based occurrence index when match appears multiple times (default 0)"},
					"offset_col":       map[string]any{"type": "integer", "description": "Column offset applied to the resolved match coordinate (default 0)"},
					"offset_row":       map[string]any{"type": "integer", "description": "Row offset applied to the resolved match coordinate (default 0)"},
					"to_col":           map[string]any{"type": "integer", "minimum": 0, "description": "Destination 0-based column coordinate (required when action is drag)"},
					"to_row":           map[string]any{"type": "integer", "minimum": 0, "description": "Destination 0-based row coordinate (required when action is drag)"},
					"scroll_direction": map[string]any{"type": "string", "enum": []string{"up", "down"}, "description": "Scroll wheel direction when action is scroll"},
					"scroll_lines":     map[string]any{"type": "integer", "minimum": 0, "description": "Number of scroll wheel ticks when action is scroll (default 3)"},
					"settle_ms":        map[string]any{"type": "integer", "description": "Wait for screen to remain unchanged for N ms"},
					"wait_for":         map[string]any{"type": "string", "description": "Regex pattern to wait for"},
					"wait_for_new":     map[string]any{"type": "string", "description": "Regex pattern to wait for a newly appearing match beyond pre-click baseline"},
					"wait_for_gone":    map[string]any{"type": "string", "description": "Regex pattern to wait until it disappears from the viewport"},
					"timeout_ms":       map[string]any{"type": "integer", "description": "Timeout in milliseconds (default 10000)"},
					"scrollback":       map[string]any{"type": "integer", "description": "Include N lines of scrollback history above viewport"},
					"styles":           map[string]any{"type": "boolean", "description": "Include non-default ANSI style spans in metadata"},
					"screenshot":       map[string]any{"type": "boolean", "description": "Include an image/png screenshot content block"},
					"ruler":            map[string]any{"type": "boolean", "description": "Draw row/column coordinate ruler on the screenshot"},
					"region":           map[string]any{"type": "string", "description": "Crop screenshot to 0-based cell region col,row,w,h (e.g. 10,5,40,12)"},
					"scale":            map[string]any{"type": "number", "description": "Scale screenshot image dimensions by factor"},
				},
				"required": []string{"name"},
			},
		},
		{
			Name:        "taimux_wait",
			Description: "Pause for a fixed duration or wait for terminal settle / regex conditions on a session.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":         map[string]any{"type": "string", "description": "Target session name"},
					"for_ms":       map[string]any{"type": "integer", "description": "Fixed duration in milliseconds to pause before checking conditions"},
					"settle_ms":    map[string]any{"type": "integer", "description": "Wait for screen to remain unchanged for N ms"},
					"wait_for":     map[string]any{"type": "string", "description": "Regex pattern to wait for"},
					"wait_for_new":  map[string]any{"type": "string", "description": "Regex pattern to wait for a newly appearing match"},
					"wait_for_gone": map[string]any{"type": "string", "description": "Regex pattern to wait until it disappears from the viewport"},
					"timeout_ms":   map[string]any{"type": "integer", "description": "Timeout in milliseconds (default 10000)"},
					"scrollback":   map[string]any{"type": "integer", "description": "Include N lines of scrollback history above viewport"},
					"styles":       map[string]any{"type": "boolean", "description": "Include non-default ANSI style spans in metadata"},
					"screenshot":   map[string]any{"type": "boolean", "description": "Include an image/png screenshot content block"},
					"ruler":        map[string]any{"type": "boolean", "description": "Draw row/column coordinate ruler on the screenshot"},
					"region":       map[string]any{"type": "string", "description": "Crop screenshot to 0-based cell region col,row,w,h (e.g. 10,5,40,12)"},
					"scale":        map[string]any{"type": "number", "description": "Scale screenshot image dimensions by factor"},
				},
				"required": []string{"name"},
			},
		},
		{
			Name:        "taimux_capture",
			Description: "Capture the current visible viewport text, cursor coordinates, metadata, optional scrollback/styles, and optional PNG screenshot.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":         map[string]any{"type": "string", "description": "Target session name"},
					"settle_ms":    map[string]any{"type": "integer", "description": "Wait for screen to remain unchanged for N ms (after first non-blank frame)"},
					"wait_for":     map[string]any{"type": "string", "description": "Regex pattern to wait for"},
					"wait_for_new":  map[string]any{"type": "string", "description": "Regex pattern to wait for a newly appearing match"},
					"wait_for_gone": map[string]any{"type": "string", "description": "Regex pattern to wait until it disappears from the viewport"},
					"timeout_ms":   map[string]any{"type": "integer", "description": "Timeout in milliseconds (default 10000)"},
					"scrollback":   map[string]any{"type": "integer", "description": "Include N lines of scrollback history above viewport"},
					"styles":       map[string]any{"type": "boolean", "description": "Include non-default ANSI style spans in metadata"},
					"screenshot":   map[string]any{"type": "boolean", "description": "Include an image/png screenshot content block"},
					"ruler":         map[string]any{"type": "boolean", "description": "Draw row/column coordinate ruler on the screenshot"},
					"region":        map[string]any{"type": "string", "description": "Crop captured text (and optional screenshot) to 0-based cell region col,row,w,h (e.g. 0,0,80,36)"},
					"trim":          map[string]any{"type": "boolean", "description": "Drop blank lines and box-drawing/border-only lines from captured text"},
					"scale":         map[string]any{"type": "number", "description": "Scale screenshot image dimensions by factor"},
				},
				"required": []string{"name"},
			},
		},
	}
	for i := range definitions {
		d := &definitions[i]
		d.InputSchema["additionalProperties"] = false
		props := d.InputSchema["properties"].(map[string]any)
		for _, field := range []string{"timeout_ms", "settle_ms", "for_ms"} {
			if value, ok := props[field].(map[string]any); ok {
				value["minimum"] = 0
				value["maximum"] = 86400000
			}
		}
		if value, ok := props["scale"].(map[string]any); ok {
			value["minimum"] = render.MinScale
			value["maximum"] = render.MaxScale
		}
		if value, ok := props["scrollback"].(map[string]any); ok {
			value["minimum"] = 0
			value["maximum"] = render.MaxScrollback
		}
		if d.Name == "taimux_send" || d.Name == "taimux_mouse" || d.Name == "taimux_wait" || d.Name == "taimux_capture" {
			props["max_bytes"] = map[string]any{
				"type":        "integer",
				"minimum":     1,
				"maximum":     app.MaxCaptureMaxBytes,
				"default":     app.DefaultCaptureMaxBytes,
				"description": "Maximum UTF-8/grapheme-safe text bytes per page (default 65536, maximum 1048576)",
			}
		}
		if d.Name == "taimux_capture" {
			props["cursor"] = map[string]any{
				"type":        "string",
				"description": "Opaque continuation cursor from a truncated capture response (cannot combine with new selectors)",
			}
		}
		if d.Name == "taimux_send" || d.Name == "taimux_mouse" {
			props["job_id"] = map[string]any{"type": "string", "description": "Explicit owning job identity; required for input to a running job"}
		}
		if d.Name == "taimux_mouse" {
			props["scroll_lines"].(map[string]any)["maximum"] = 1000
		}
		if d.Name == "taimux_send" {
			props["text"] = map[string]any{"type": "string", "description": "Literal text; mutually exclusive with keys"}
			d.InputSchema["required"] = []string{"name"}
			d.InputSchema["oneOf"] = []any{map[string]any{"required": []string{"keys"}, "not": map[string]any{"required": []string{"text"}}}, map[string]any{"required": []string{"text"}, "not": map[string]any{"required": []string{"keys"}}}}
		}
	}
	return append(definitions, jobToolDefinitions()...)

}
