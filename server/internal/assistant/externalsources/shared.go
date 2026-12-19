package externalsources

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// What the external sources use of the root package's small helpers, here so they do not reach back for them. Each is
// a copy of the root's (named after it), which keeps its own.

// randomHex is n random bytes in hex (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// reversibleSettingJSON is v as JSON, for a fleet autonomy audit's before, after and restore arguments; the watch
// rules and statuses it gets always encode (the root's settings_tool.go).
func reversibleSettingJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// errNoDirection is a binding's direction that does not exist (the root's direction_progress.go).
var errNoDirection = errors.New("no such direction: GET /api/v1/assistant/leaders lists them")
