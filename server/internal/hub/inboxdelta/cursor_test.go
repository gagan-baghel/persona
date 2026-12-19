package inboxdelta

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestInboxCursorsRoundTrip(t *testing.T) {
	ids := []string{"assistant", "m<&>"}
	c := Join(ids, []string{"e.1", "f.2"}, false)
	if got := Split(c, false, ids); got["assistant"] != "e.1" || got["m<&>"] != "f.2" || len(got) != 2 {
		t.Fatalf("%q → %v", c, got)
	}
	// Decoding directly into [2]string would silently accept an extra field.
	extra := cursorPrefix + base64.RawURLEncoding.EncodeToString([]byte(`[["assistant","e.1","extra"],["m<&>","f.2"]]`))
	for _, bad := range []string{"", "x", "m1.!!", "m1." + "e30", extra, Join(ids, []string{"e.1", ""}, false)} {
		if got := Split(bad, false, ids); len(got) != 0 {
			t.Fatalf("%q read as %v", bad, got)
		}
	}
}

func TestStampKeepsManagerIdentityAcrossRemovals(t *testing.T) {
	ids := []string{"a", "b"}
	heads := []assistantwire.InboxSinceHead{
		{Cursor: "1", Delta: true, Removed: []json.RawMessage{json.RawMessage(`{"id":"x"}`)}},
		{Cursor: "2", Delta: true, Removed: []json.RawMessage{json.RawMessage(`{"id":"x","manager":"stale"}`)}},
	}
	top := map[string]json.RawMessage{"items": json.RawMessage("[]")}
	Stamp(top, ids, heads, true, true)
	var cursor string
	if err := json.Unmarshal(top["cursor"], &cursor); err != nil {
		t.Fatal(err)
	}
	if parts := Split(cursor, true, ids); parts["a"] != "1" || parts["b"] != "2" || Split(cursor, false, ids) != nil {
		t.Fatalf("wrong cursor shape or order %q", cursor)
	}
	if string(top["removed"]) != `[{"id":"x","manager":"a"},{"id":"x","manager":"b"}]` || string(top["delta"]) != "true" {
		t.Fatalf("delta metadata %s", top)
	}
	Stamp(top, ids, heads, true, false)
	if top["delta"] != nil || top["removed"] != nil || string(top["items"]) != "[]" {
		t.Fatalf("full metadata %s", top)
	}
}
