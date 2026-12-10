package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/amagyar/taimux/internal/app"
	"github.com/amagyar/taimux/internal/render"
)

func jobToolDefinitions() []ToolDefinition {
	descriptions := map[string]string{
		"submit": "Submit a durable command job in the session's stateful shell; output is combined PTY text stored up to runtime.max_output_bytes (default 256 MiB) and final exit_code remains null until completion.",
		"status": "Inspect the current state, exit_code (null until known), and reason of a durable command job.",
		"output": "Read paginated UTF-8 PTY output from a durable command job starting at raw stream byte offset.",
		"wait":   "Wait for a durable command job to finish (timeout_ms: 0 waits indefinitely); cancelling or timing out the observer does not cancel the job.",
		"cancel": "Send Ctrl+C to cancel a running durable command job and return its updated state.",
	}
	var result []ToolDefinition
	for _, operation := range []string{"submit", "status", "output", "wait", "cancel"} {
		properties := map[string]any{}
		required := []string{"job_id"}
		if operation == "submit" {
			properties["name"] = map[string]any{"type": "string", "description": "Session with an idle supported shell"}
			properties["command"] = map[string]any{"type": "string", "description": "Command sourced in the session's stateful shell"}
			required = []string{"name", "command"}
		} else {
			properties["job_id"] = map[string]any{"type": "string", "description": "Opaque durable job ID returned by submit or exec"}
		}
		if operation == "output" {
			properties["offset"] = map[string]any{"type": "integer", "minimum": 0, "description": "Raw stream byte position from the preceding next_offset"}
			properties["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": app.MaximumReadLimit, "default": app.DefaultReadLimit, "description": "UTF-8 response text byte budget; default 64 KiB, maximum 1 MiB"}
		}
		if operation == "wait" {
			properties["timeout_ms"] = map[string]any{"type": "integer", "minimum": 0, "maximum": 86400000, "default": 30000, "description": "Observer timeout in milliseconds (0 waits indefinitely; default 30000); accepted command execution continues"}
		}
		result = append(result, ToolDefinition{Name: "taimux_job_" + operation, Description: descriptions[operation], InputSchema: map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}})
	}
	return result
}

func (s *Server) validateTool(ctx context.Context, name string, raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return &app.Error{Code: "invalid_argument", Message: "arguments: null is not supported; pass a JSON object"}
	}
	fields := map[string]json.RawMessage{}
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &fields); err != nil {
			return &app.Error{Code: "invalid_argument", Message: "arguments: must be a JSON object"}
		}
	}
	for _, definition := range ToolDefinitions() {
		if definition.Name != name {
			continue
		}
		properties := definition.InputSchema["properties"].(map[string]any)
		for field, value := range fields {
			if _, ok := properties[field]; !ok {
				return &app.Error{Code: "invalid_argument", Message: field + ": unknown argument"}
			}
			if string(bytes.TrimSpace(value)) == "null" {
				return &app.Error{Code: "invalid_argument", Message: field + ": null is not supported"}
			}
		}
		if reqs, ok := definition.InputSchema["required"].([]string); ok {
			for _, req := range reqs {
				if _, exists := fields[req]; !exists {
					return &app.Error{Code: "invalid_argument", Message: req + ": is required"}
				}
			}
		}
	}
	for _, field := range []string{"timeout_ms", "settle_ms", "for_ms", "scrollback", "scroll_lines", "max_bytes", "limit", "offset"} {
		if value, exists := fields[field]; exists {
			var number int64
			if err := json.Unmarshal(value, &number); err != nil {
				return &app.Error{Code: "invalid_argument", Message: field + ": must be an integer"}
			}
			minValue := int64(0)
			maxValue := int64(86400000)
			switch field {
			case "scroll_lines":
				maxValue = 1000
			case "scrollback":
				maxValue = render.MaxScrollback
			case "max_bytes":
				minValue = 1
				maxValue = app.MaxCaptureMaxBytes
			case "limit":
				minValue = 1
				maxValue = app.MaximumReadLimit
			case "offset":
				maxValue = math.MaxInt64
			}
			if number < minValue || number > maxValue {
				return &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("%s: must be between %d and %d", field, minValue, maxValue)}
			}
		}
	}
	if name == "taimux_resize" {
		for _, field := range []string{"cols", "rows"} {
			rawVal, ok := fields[field]
			if !ok {
				return &app.Error{Code: "invalid_argument", Message: field + ": is required"}
			}
			var n int
			if err := json.Unmarshal(rawVal, &n); err != nil {
				return &app.Error{Code: "invalid_argument", Message: field + ": must be an integer"}
			}
		}
	}
	if name == "taimux_start" {
		if rawCols, ok := fields["cols"]; ok {
			var cols int
			if err := json.Unmarshal(rawCols, &cols); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "cols: must be an integer"}
			}
			if cols < app.MinViewportCols || cols > app.MaxViewportCols {
				return &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("cols: must be between %d and %d", app.MinViewportCols, app.MaxViewportCols)}
			}
		}
		if rawRows, ok := fields["rows"]; ok {
			var rows int
			if err := json.Unmarshal(rawRows, &rows); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "rows: must be an integer"}
			}
			if rows < app.MinViewportRows || rows > app.MaxViewportRows {
				return &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("rows: must be between %d and %d", app.MinViewportRows, app.MaxViewportRows)}
			}
		}
		if rawContainment, ok := fields["containment"]; ok {
			var mode string
			if err := json.Unmarshal(rawContainment, &mode); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "containment: must be a string"}
			}
			if mode != "native" && mode != "full" {
				return &app.Error{Code: "invalid_argument", Message: "containment: must be \"native\" or \"full\""}
			}
		}
		if rawEngine, ok := fields["engine"]; ok {
			var eng string
			if err := json.Unmarshal(rawEngine, &eng); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "engine: must be a string"}
			}
			if eng != "auto" && eng != "podman" && eng != "docker" {
				return &app.Error{Code: "invalid_argument", Message: "engine: must be \"auto\", \"podman\", or \"docker\""}
			}
		}
	}
	if name == "taimux_capture" {
		if cursorRaw, hasCursor := fields["cursor"]; hasCursor {
			var cursor string
			if err := json.Unmarshal(cursorRaw, &cursor); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "cursor: must be a string"}
			}
			if cursor != "" {
				var scrollback, settleMs int
				var waitFor, waitForNew, waitForGone, region string
				var styles, trim, screenshot, ruler bool
				var scale float64
				_ = json.Unmarshal(fields["scrollback"], &scrollback)
				_ = json.Unmarshal(fields["settle_ms"], &settleMs)
				_ = json.Unmarshal(fields["wait_for"], &waitFor)
				_ = json.Unmarshal(fields["wait_for_new"], &waitForNew)
				_ = json.Unmarshal(fields["wait_for_gone"], &waitForGone)
				_ = json.Unmarshal(fields["styles"], &styles)
				_ = json.Unmarshal(fields["trim"], &trim)
				_ = json.Unmarshal(fields["screenshot"], &screenshot)
				_ = json.Unmarshal(fields["ruler"], &ruler)
				_ = json.Unmarshal(fields["region"], &region)
				_ = json.Unmarshal(fields["scale"], &scale)
				hasShot := screenshot || ruler || scale != 0
				if err := app.ValidateContinuation(cursor, scrollback, waitFor, waitForNew, waitForGone, 0, styles, trim, region, hasShot); err != nil {
					return err
				}
				if settleMs != 0 {
					return &app.Error{Code: "invalid_argument", Message: "cursor: cannot be combined with wait_for, wait_for_new, wait_for_gone, or settle"}
				}
			}
		}
	}
	if name == "taimux_send" {
		_, hasText := fields["text"]
		_, hasKeys := fields["keys"]
		if hasText == hasKeys {
			return &app.Error{Code: "invalid_argument", Message: "text: supply exactly one of text or keys"}
		}
		if rawDelay, ok := fields["enter_delay"]; ok {
			var delayStr string
			if err := json.Unmarshal(rawDelay, &delayStr); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "enter_delay: must be a duration string"}
			}
			if strings.TrimSpace(delayStr) != "" {
				d, err := time.ParseDuration(strings.TrimSpace(delayStr))
				if err != nil {
					return &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("enter_delay: invalid duration %q: %v", delayStr, err)}
				}
				if err := app.ValidateEnterDelay(d); err != nil {
					return err
				}
			}
		}
	}
	if name == "taimux_mouse" {
		var matchStr string
		if rawMatch, ok := fields["match"]; ok {
			if err := json.Unmarshal(rawMatch, &matchStr); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "match: must be a string"}
			}
		}
		hasMatch := strings.TrimSpace(matchStr) != ""
		_, hasCol := fields["col"]
		_, hasRow := fields["row"]
		if hasMatch && (hasCol || hasRow) {
			return &app.Error{Code: "invalid_argument", Message: "match: cannot combine match with col/row coordinates"}
		}
		if !hasMatch && (!hasCol || !hasRow) {
			return &app.Error{Code: "invalid_argument", Message: "mouse: provide either col and row, or match"}
		}
		if rawIdx, ok := fields["match_index"]; ok {
			var idx int
			if err := json.Unmarshal(rawIdx, &idx); err != nil || idx < 0 {
				return &app.Error{Code: "invalid_argument", Message: "match_index: must be a nonnegative integer"}
			}
		}
		var action string
		if rawAction, ok := fields["action"]; ok {
			if err := json.Unmarshal(rawAction, &action); err != nil {
				return &app.Error{Code: "invalid_argument", Message: "action: must be a string"}
			}
		}
		if action == "drag" {
			for _, field := range []string{"to_col", "to_row"} {
				rawDest, ok := fields[field]
				if !ok {
					return &app.Error{Code: "invalid_argument", Message: field + ": is required when action is \"drag\""}
				}
				var dest int
				if err := json.Unmarshal(rawDest, &dest); err != nil || dest < 0 {
					return &app.Error{Code: "invalid_argument", Message: field + ": must be a nonnegative integer"}
				}
			}
		}
	}
	var screenshot bool
	_ = json.Unmarshal(fields["screenshot"], &screenshot)
	_, hasRegion := fields["region"]
	_, hasScale := fields["scale"]
	if screenshot || hasScale {
		var session, region string
		var scale float64
		var ruler bool
		_ = json.Unmarshal(fields["name"], &session)
		_ = json.Unmarshal(fields["region"], &region)
		_ = json.Unmarshal(fields["scale"], &scale)
		_ = json.Unmarshal(fields["ruler"], &ruler)
		if hasScale && scale == 0 {
			return &app.Error{Code: "invalid_argument", Message: "scale: must be between 0.25 and 4"}
		}
		info, err := s.Service.Session(ctx, session)
		if err != nil {
			return err
		}
		return app.ValidateScreenshot(region, scale, s.Config.Screenshot.FontSize, info.Cols, info.Rows, s.Config.Screenshot.Ruler || ruler)
	}
	if hasRegion {
		var region string
		if err := json.Unmarshal(fields["region"], &region); err != nil {
			return &app.Error{Code: "invalid_argument", Message: "region: must be a string"}
		}
		if _, err := render.ParseCropRegion(region); err != nil {
			return &app.Error{Code: "invalid_argument", Message: "region: " + err.Error()}
		}
	}
	return nil
}
