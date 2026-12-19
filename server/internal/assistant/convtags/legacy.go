package convtags

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"net/http"
	"slices"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// decodeGroupCommand accepts the two shapes sent by Web before conditional writes.
// A misspelled or null precondition must never turn into an unconditional edit.
func decodeGroupCommand[T assistantwire.ConversationGroupMove | assistantwire.ConversationGroupRename](w http.ResponseWriter, r *http.Request, dst *T) bool {
	var raw json.RawMessage
	if reqbody.Decode(w, r, &raw, bodyMax) != nil || jsonv2.Unmarshal(raw, dst) != nil {
		return false
	}
	var fields map[string]jsontext.Value
	if jsonv2.Unmarshal(raw, &fields) != nil {
		return false
	}
	expected, present := fields["expected_conversation_groups"]
	if present && expected.Kind() != '[' {
		return false
	}
	switch any(dst).(type) {
	case *assistantwire.ConversationGroupMove:
		if fields["group"].Kind() != '"' {
			return false
		}
		if color, ok := fields["color"]; ok {
			if color.Kind() != '"' {
				return false
			}
			delete(fields, "color")
		}
		return present || len(fields) == 1
	case *assistantwire.ConversationGroupRename:
		return fields["from"].Kind() == '"' && fields["to"].Kind() == '"' && (present || len(fields) == 2)
	}
	return false
}

// PutLegacyGroupList handles only Web's standalone profile PUT. On success the caller
// returns an assistant profile, just as it did before the dedicated group route.
// Reject full-profile echoes before applying any other setting or side effect.
func (e Editor[P]) PutLegacyGroupList(w http.ResponseWriter, r *http.Request, raw []byte, expireProfile func()) bool {
	var in struct {
		Groups []assistantwire.ConversationGroup `json:"conversation_groups"`
	}
	if r.Method != http.MethodPut || len(raw) > bodyMax ||
		jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil || in.Groups == nil {
		apierr.Write(w, http.StatusConflict, settings.ErrProfileConflict)
		return false
	}
	var changed bool
	next, err := NormalizeGroups(in.Groups)
	if err == nil {
		changed, err = e.replaceGroups(r.Context(), nil, next)
	}
	if err != nil {
		writeResult(w, false, err)
		return false
	}
	if !changed {
		// A no-op read the durable list but installed no profile. Another manager
		// may have changed the list during this manager's cache lifetime.
		expireProfile()
	}
	return true
}

// A Web list submission was one reorder, recolor, removal or undo. A list that
// also replaces a name could restore a group renamed since that tab last read it.
// This cannot detect a stale edit indistinguishable from a single valid action.
func legacyListEdit(before, after []assistantwire.ConversationGroup) bool {
	if len(before) != len(after) {
		if len(before) < len(after) {
			before, after = after, before
		}
		if len(before) != len(after)+1 {
			return false
		}
		i := 0
		for i < len(after) && before[i] == after[i] {
			i++
		}
		return slices.Equal(before[i+1:], after[i:])
	}
	// Both lists contain at most GroupsMax entries with distinct names.
	changes := 0
	for i, group := range after {
		if group.Tag != before[i].Tag {
			// Reordering keeps every tag and its color together.
			for _, item := range after {
				if !slices.Contains(before, item) {
					return false
				}
			}
			return true
		}
		if group.Color != before[i].Color {
			changes++
		}
	}
	return changes <= 1
}
