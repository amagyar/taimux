package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/adev/taimux/internal/app"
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
	for _, field := range []string{"timeout_ms", "settle_ms", "for_ms", "scrollback", "scroll_lines"} {
		if value, exists := fields[field]; exists {
			var number int64
			if err := json.Unmarshal(value, &number); err != nil {
				return &app.Error{Code: "invalid_argument", Message: field + ": must be an integer"}
			}
			maxValue := int64(86400000)
			if field == "scroll_lines" {
				maxValue = 1000
			}
			if number < 0 || number > maxValue {
				return &app.Error{Code: "invalid_argument", Message: fmt.Sprintf("%s: must be between 0 and %d", field, maxValue)}
			}
		}
	}
	if name == "taimux_send" {
		_, hasText := fields["text"]
		_, hasKeys := fields["keys"]
		if hasText == hasKeys {
			return &app.Error{Code: "invalid_argument", Message: "text: supply exactly one of text or keys"}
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
			return &app.Error{Code: "invalid_argument", Message: "scale: must be greater than 0"}
		}
		info, err := s.Service.Session(ctx, session)
		if err != nil {
			return err
		}
		return app.ValidateScreenshot(region, scale, s.Config.Screenshot.FontSize, info.Cols, info.Rows, s.Config.Screenshot.Ruler || ruler)
	}
	return nil
}
