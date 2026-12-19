package inboxdelta

import (
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// StoredSources combines source presence across the same ordered set of managers
// as the list. A missing or invalid value makes the answer unknown. Preserve the
// legacy omission when no manager sent the field at all.
func StoredSources(n int, read func(int) (raw json.RawMessage, present bool)) map[string]json.RawMessage {
	var merged assistantwire.InboxStoredSources
	found, complete := false, true
	for i := range n {
		raw, present := read(i)
		found = found || present
		var current assistantwire.InboxStoredSources
		if !present || string(raw) == "null" || json.Unmarshal(raw, &current) != nil {
			complete = false
			continue
		}
		merged.Lark = merged.Lark || current.Lark
		merged.Mail = merged.Mail || current.Mail
	}
	if !found {
		return nil
	}
	if !complete {
		return map[string]json.RawMessage{"stored_sources": json.RawMessage("null")}
	}
	raw, _ := json.Marshal(merged)
	return map[string]json.RawMessage{"stored_sources": raw}
}
