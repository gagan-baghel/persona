package toolschema

import (
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	// ClipboardFileMax holds keys and certificates while rejecting unrelated large files.
	ClipboardFileMax = 64 << 10
	// ClipboardTailMin avoids revealing the ending of short copied values.
	ClipboardTailMin = 16
)

// ClipboardFileDefinition adds the local file arguments to phone_clipboard_set.
// The argument is read only by the MCP process in the calling agent's sandbox.
func ClipboardFileDefinition(schema json.RawMessage, description string) (json.RawMessage, string) {
	var s map[string]json.RawMessage
	if json.Unmarshal(schema, &s) != nil || s == nil {
		return schema, description
	}
	var properties map[string]json.RawMessage
	if raw, ok := s["properties"]; ok && json.Unmarshal(raw, &properties) != nil {
		return schema, description
	}
	if properties == nil {
		properties = map[string]json.RawMessage{}
	}
	properties["file"], _ = json.Marshal(map[string]any{"type": "string", "description": prompts.RenderPhoneClipboardFileOption()})
	properties["trim"], _ = json.Marshal(map[string]any{"type": "boolean", "default": true,
		"description": prompts.RenderPhoneClipboardTrimOption()})
	s["properties"], _ = json.Marshal(properties)
	var required []string
	if raw, ok := s["required"]; ok && json.Unmarshal(raw, &required) == nil {
		required = slices.DeleteFunc(required, func(name string) bool { return name == "text" })
		if len(required) == 0 {
			delete(s, "required")
		} else {
			s["required"], _ = json.Marshal(required)
		}
	}
	out, err := json.Marshal(s)
	if err != nil {
		return schema, description
	}
	return out, prompts.RenderPhoneClipboardFile(prompts.PhoneClipboardFile{Description: description,
		MaxKiB: ClipboardFileMax >> 10, TailMin: ClipboardTailMin})
}
