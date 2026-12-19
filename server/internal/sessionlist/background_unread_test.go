package sessionlist

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestBackgroundUnreadBindsCursorAndDeltas(t *testing.T) {
	var index Index
	for _, raw := range []string{"background_unread=maybe", "background_unread=0&background_unread=1"} {
		v, _ := url.ParseQuery(raw)
		if _, err := Parse(v); err == nil || !Enabled(v) {
			t.Fatalf("accepted %s", raw)
		}
	}
	a := Item{ID: "a", State: "unread", Full: "a"}
	b := Item{ID: "b", State: "unread", Full: "b"}
	c := Item{ID: "c", State: "unread", Full: "c", Fold: &Fold{BackgroundUnread: true}}
	index.Replace("machine", []Item{a, b, c})
	o := Options{Limit: 1, BackgroundUnread: "0"}
	first, err := index.Query(o)
	if err != nil || first.Total != 2 || first.NextCursor == "" {
		t.Fatalf("first %+v: %v", first, err)
	}
	if _, err = index.Query(Options{Cursor: first.NextCursor, BackgroundUnread: "1"}); err == nil {
		t.Fatal("cursor crossed filters")
	}
	o.Since, o.Limit = first.Revision, 10
	a.Fold, c.Fold = c.Fold, nil
	index.Replace("machine", []Item{a, b, c})
	page, err := index.Query(o)
	if err != nil || len(page.Added) != 1 || page.Added[0] != "c" || len(page.Remove) != 1 || page.Remove[0] != "a" {
		t.Fatalf("delta %+v: %v", page, err)
	}
}

func TestIndexedRowProjectsAssistantRoutineTaskQuietDisplay(t *testing.T) {
	row := proto.Session{
		MachineID: "mac",
		SessionID: "routine-asst",
		Assistant: true,
		Origin:    "task",
		State:     proto.StateUnread,
		Status:    proto.StatusDone,
	}
	row.ProjectUnreadQuiet(false, true, false)
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	item := IndexedRow("mac", ListID("mac", row.SessionID), &row, false, "", "", "", proto.SessionChildren{}, raw, Item{})
	if item.Fold == nil || !item.Fold.BackgroundUnread || !item.Fold.BackgroundUnreadSet || item.Fold.UnreadDisplay != nil {
		t.Fatalf("expected BackgroundUnreadSet without synthetic assistant UnreadDisplay, got fold=%+v", item.Fold)
	}
	var index Index
	index.Replace("mac", []Item{item})

	// Display page folds it under agent_introduced=0 and counts it, while returned JSON keeps canonical agent_introduced=false.
	hidden, err := index.Query(Options{Limit: 10, State: proto.StateUnread, AgentIntroduced: "0", ProjectUnread: true})
	if err != nil || len(hidden.Sessions) != 0 {
		t.Fatalf("projected agent_introduced=0: %+v, %v", hidden, err)
	}
	shown, err := index.Query(Options{Limit: 10, State: proto.StateUnread, ProjectUnread: true})
	if err != nil || len(shown.Sessions) != 1 {
		t.Fatalf("projected all unread: %+v, %v", shown, err)
	}
	var decoded proto.Session
	if err := json.Unmarshal(shown.Sessions[0].(json.RawMessage), &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.BackgroundUnread() || decoded.AgentIntroduced() {
		t.Fatalf("assistant row JSON contaminated: background_unread=%v agent_introduced=%v", decoded.BackgroundUnread(), decoded.AgentIntroduced())
	}
	counts, err := index.Counts(Options{State: proto.StateUnread, ProjectUnread: true})
	if err != nil || counts.State[proto.StateUnread] != 1 || counts.AgentIntroducedUnread != 1 {
		t.Fatalf("projected counts: %+v, %v", counts, err)
	}
	canon, err := index.Query(Options{Limit: 10, State: proto.StateUnread, AgentIntroduced: "0", ProjectUnread: false})
	if err != nil || len(canon.Sessions) != 1 {
		t.Fatalf("canonical agent_introduced=0: %+v, %v", canon, err)
	}
}
