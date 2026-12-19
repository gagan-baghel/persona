// Package inboxdelta combines manager cursors and removal metadata for a merged Inbox.
//
//persona:layer library
package inboxdelta

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const cursorPrefix = "m1."

func cursorHead(omitFolded bool) string {
	if omitFolded {
		// A dot cannot occur in the old base64 payload. Bind the shape even if a manager ignores folded.
		return cursorPrefix + "folded-omit."
	}
	return cursorPrefix
}

// Split returns the parts only for the same shape and ordered managers.
// No remaining manager can remove a departed manager's rows or change their order.
func Split(s string, omitFolded bool, ids []string) map[string]string {
	rest, ok := strings.CutPrefix(s, cursorHead(omitFolded))
	if !ok {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(rest)
	if err != nil {
		return nil
	}
	var pairs [][]string
	if json.Unmarshal(raw, &pairs) != nil || len(pairs) != len(ids) {
		return nil
	}
	out := make(map[string]string, len(pairs))
	for i, p := range pairs {
		if len(p) != 2 || p[0] != ids[i] || p[1] == "" {
			return nil
		}
		out[p[0]] = p[1]
	}
	return out
}

// Join returns the merged cursor of the managers' cursors, in the managers' order.
func Join(ids, cursors []string, omitFolded bool) string {
	pairs := make([][2]string, len(ids))
	for i := range ids {
		pairs[i] = [2]string{ids[i], cursors[i]}
	}
	raw, _ := json.Marshal(pairs)
	return cursorHead(omitFolded) + base64.RawURLEncoding.EncodeToString(raw)
}

// Stamp replaces the first manager's delta metadata on a merged list. The
// ordered heads correspond to ids, after any retries for a full response.
func Stamp(top map[string]json.RawMessage, ids []string, heads []assistantwire.InboxSinceHead, omitFolded, delta bool) {
	cursors := make([]string, len(ids))
	for i := range heads {
		cursors[i] = heads[i].Cursor
	}
	top["cursor"], _ = json.Marshal(Join(ids, cursors, omitFolded))
	delete(top, "delta")
	delete(top, "removed")
	if delta {
		top["delta"] = json.RawMessage("true")
		removed := []json.RawMessage{}
		for i, id := range ids {
			for _, rm := range heads[i].Removed {
				var o map[string]json.RawMessage
				if json.Unmarshal(rm, &o) != nil || o == nil {
					continue
				}
				o["manager"], _ = json.Marshal(id)
				b, _ := json.Marshal(o)
				removed = append(removed, b)
			}
		}
		top["removed"], _ = json.Marshal(removed)
	}
}
