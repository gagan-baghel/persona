// Package deltatest simulates a manager's full and incremental Inbox replies.
//
//persona:layer testkit
package deltatest

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Manager answers since as a manager does (assistant/inbox_delta.go), from canned Lists: cursor "c<n>" is the
// n-th; a cursor it holds gets the delta to now, any other the whole list.
type Manager struct {
	Lists   [][]string // the items' ids (each item {"id":id,"title":id}) of each list it had, newest last
	Stored  *assistantwire.InboxStoredSources
	Fail    bool
	NoSince bool // an older manager: the whole list, no cursor
	Asked   []string
}

// Answer records the requested cursor and returns the latest list or its delta.
func (m *Manager) Answer(w http.ResponseWriter, r *http.Request) {
	since := r.URL.Query().Get("since")
	m.Asked = append(m.Asked, since)
	if m.Fail {
		http.Error(w, `{"error":"down"}`, http.StatusServiceUnavailable)
		return
	}
	now := m.Lists[len(m.Lists)-1]
	item := func(id string) json.RawMessage { return json.RawMessage(`{"id":"` + id + `","title":"` + id + `"}`) }
	out := map[string]any{"as_of": "t", "triage": map[string]any{}}
	if m.Stored != nil {
		out["stored_sources"] = m.Stored
	}
	items := []json.RawMessage{}
	if m.NoSince {
		for _, id := range now {
			items = append(items, item(id))
		}
		out["items"] = items
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	out["cursor"] = "c" + string(rune('0'+len(m.Lists)-1))
	n := -1
	if strings.HasPrefix(since, "c") && len(since) == 2 {
		n = int(since[1] - '0')
	}
	if n < 0 || n >= len(m.Lists) {
		for _, id := range now {
			items = append(items, item(id))
		}
		out["items"] = items
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	old := m.Lists[n]
	removed := []map[string]string{}
	for _, id := range old {
		if !slices.Contains(now, id) {
			removed = append(removed, map[string]string{"id": id})
		}
	}
	for _, id := range now {
		if !slices.Contains(old, id) {
			items = append(items, item(id))
		}
	}
	out["items"], out["delta"], out["removed"] = items, true, removed
	_ = json.NewEncoder(w).Encode(out)
}
