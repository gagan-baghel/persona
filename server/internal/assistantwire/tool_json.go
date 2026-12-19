package assistantwire

import "encoding/json"

// ToolJSON encodes a compact MCP tool response without introducing a second response contract.
func ToolJSON(v any) (string, error) {
	raw, err := json.Marshal(v)
	return string(raw), err
}
