package nodekit

import (
	"cmp"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/proto"
)

// QuotedExecutable returns the first absolute node executable path encoded as a
// JSON string for prompt instructions, or "" when none is an absolute path.
func QuotedExecutable(paths ...string) string {
	program := cmp.Or(paths...)
	if !proto.NodeAbs(program) {
		return ""
	}
	encoded, err := json.Marshal(program)
	if err != nil {
		return ""
	}
	return string(encoded)
}
