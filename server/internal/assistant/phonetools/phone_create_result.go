// Package phonetools provides shared helpers for phone tool results across the assistant and meeting rooms.
//
//persona:layer library
package phonetools

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// CreateResultWithSource carries the hub's executing-device attribution into the JSON that quick-result cards
// parse. Payload source claims are removed before attested values are added. Failures, malformed responses and
// unrelated tools keep their original content; legacy and queued payloads without source claims stay byte-identical.
func CreateResultWithSource(tool string, res proto.ToolResult) proto.ToolResult {
	if tool != "phone_calendar_create_event" && tool != "phone_reminders_create" || res.IsError {
		return res
	}
	sourceName := strings.TrimSpace(res.SourceDeviceName)
	sourcePlatform := strings.TrimSpace(res.SourceDevicePlatform)
	res.SourceDeviceName, res.SourceDevicePlatform = sourceName, sourcePlatform
	res.Content = slices.Clone(res.Content)
	for i, content := range res.Content {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal([]byte(content.Text), &payload); err != nil || payload == nil {
			continue
		}
		var state string
		queued := payload["state"] != nil && json.Unmarshal(payload["state"], &state) == nil && state == "queued"
		_, hasName := payload["source_device_name"]
		_, hasPlatform := payload["source_device_platform"]
		if (queued || sourceName == "" && sourcePlatform == "") && !hasName && !hasPlatform {
			continue
		}
		delete(payload, "source_device_name")
		delete(payload, "source_device_platform")
		if !queued {
			if sourceName != "" {
				raw, _ := json.Marshal(sourceName)
				payload["source_device_name"] = raw
			}
			if sourcePlatform != "" {
				raw, _ := json.Marshal(sourcePlatform)
				payload["source_device_platform"] = raw
			}
		}
		text, err := json.Marshal(payload)
		if err != nil {
			continue
		}
		res.Content[i].Text = string(text)
	}
	return res
}
