package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/adev/taimux/internal/app"
	"github.com/adev/taimux/internal/render"
)

func jobToolDefinitions() []ToolDefinition {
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
			properties["timeout_ms"] = map[string]any{"type": "integer", "minimum": 0, "maximum": 86400000, "default": 30000, "description": "Observer timeout; accepted command execution continues"}
		}
		result = append(result, ToolDefinition{Name: "taimux_job_" + operation, Description: "Durable command " + operation + "; output is combined PTY text and final exit_code remains null until known", InputSchema: map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}})
		if operation == "submit" {
			result[len(result)-1].Description += "; stored output defaults to 256 MiB per job through runtime.max_output_bytes"
		}
	}
	return result
}

func (s *Server) validateTool(ctx context.Context, name string, raw json.RawMessage) error {
	var fields map[string]json.RawMessage
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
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
			if string(value) == "null" {
				return &app.Error{Code: "invalid_argument", Message: field + ": null is not supported"}
			}
		}
	}
	for _, field := range []string{"timeout_ms", "settle_ms", "for_ms", "scrollback", "scroll_lines", "max_bytes"} {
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
	}
	var screenshot bool
	_ = json.Unmarshal(fields["screenshot"], &screenshot)
	_, hasRegion := fields["region"]
	_, hasScale := fields["scale"]
	if screenshot || hasRegion || hasScale {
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
	return nil
}
