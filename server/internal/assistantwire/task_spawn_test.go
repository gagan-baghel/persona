package assistantwire

import (
	"encoding/json"
	"testing"
)

func TestDecodeTaskSpawnRefusesUnscopedArguments(t *testing.T) {
	for _, args := range []string{
		`{}`, `null`, `[]`, `{"title":"x","prompt":" "}`, `{"title":"x","prompt":"x"}{}`,
		`{"title":"x","prompt":"x","todo_id":"another"}`,
		`{"title":"x","prompt":"x","machine":"other"}`,
		`{"title":"x","prompt":"x","session_id":"another"}`,
		`{"title":"x","prompt":"x","cwd":"/elsewhere"}`,
		`{"title":"x","prompt":"x","permission":"bypassPermissions"}`,
		`{"title":"x","prompt":"x","role":"leader"}`,
	} {
		t.Run(args, func(t *testing.T) {
			for _, rolesEnabled := range []bool{false, true} {
				if _, err := DecodeTaskSpawn(json.RawMessage(args), rolesEnabled); err == nil {
					t.Errorf("DecodeTaskSpawn accepted unscoped arguments with rolesEnabled=%v", rolesEnabled)
				}
			}
		})
	}
}
