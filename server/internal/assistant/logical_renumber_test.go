//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/searchindex"
	"github.com/nwverse/persona/server/internal/proto"
)

// A reader of a switched conversation holds a cursor from the agy turn's live steps. Once the export renumbers the
// turn, the read after that cursor answers with the conversation's new history, from which the reader starts over,
// instead of failing with "invalid source span"; a read from the start then has the export.
func TestLogicalReadPastARenumberedAgyTurnStartsOver(t *testing.T) {
	x := agyTurnFixture(t)
	live := x.read(t, 0)
	if intValue(live.ToSeq) != 14 || len(live.Items) != 10 || live.History == "" {
		t.Fatalf("the live turn: %+v", live)
	}
	x.renumber()
	page := x.read(t, 14)
	if page.History == "" || page.History == live.History || len(page.Items) != 0 {
		t.Fatalf("read past the export's end: %+v (the live turn's history %q)", page, live.History)
	}
	again := x.read(t, 0)
	if again.History != page.History || intValue(again.ToSeq) != 11 || len(again.Items) != 7 {
		t.Fatalf("read again from the start: %+v", again)
	}
	if last := again.Items[len(again.Items)-1]; last.Seq != 11 || !strings.HasPrefix(last.Text, "ExportWord") {
		t.Fatalf("the export's last step: %+v", last)
	}
	for _, it := range again.Items {
		if strings.Contains(it.Text, "LiveDraftWord") {
			t.Fatalf("a live step outlived the export: %+v", it)
		}
	}
}

// The chat search index read the agy turn's live steps. After the export renumbers the turn, its next read brings
// the conversation's new history: it reads the conversation again from the start, keeps the export's words and
// drops the live steps', instead of failing every minute until agy's steps pass its stale cursor.
func TestSearchIndexStartsOverWhenAgyRenumbersASwitchedConversation(t *testing.T) {
	x := agyTurnFixture(t)
	ctx := t.Context()
	chat := proto.Session{MachineID: "server", SessionID: "side-chat"}
	cur, done, err := x.s.searchIndex().ReadIntoIndex(ctx, x.d, chat, searchindex.IndexCursor{}, false)
	if err != nil || !done || cur.IndexAfterSeq() != 14 || x.searchHits(t, "LiveDraftWord") != 1 {
		t.Fatalf("indexing the live turn: %+v done %v: %v", cur, done, err)
	}
	x.renumber()
	next, done, err := x.s.searchIndex().ReadIntoIndex(ctx, x.d, chat, cur, false)
	if err != nil || !done || next.IndexHistory() == cur.IndexHistory() || next.IndexAfterSeq() != 11 {
		t.Fatalf("after the export: %+v done %v: %v", next, done, err)
	}
	if x.searchHits(t, "ExportWord") != 1 || x.searchHits(t, "LiveDraftWord") != 0 {
		t.Fatal("the index kept the live steps' words or missed the export's")
	}
}

// After the export renumbers the turn, a client reconnects with its cursor from the live steps. The runtime's
// backlog for that watch has from_seq past to_seq; the manager forwards it as an empty batch at the source's end
// with the conversation's new history, which tells the client to start over, where it used to drop it. The next
// turn's live steps then follow on the new numbering.
func TestLogicalBacklogPastARenumberedAgyTurnReachesTheClient(t *testing.T) {
	x := agyTurnFixture(t)
	ctx := t.Context()
	live := x.read(t, 0)
	x.renumber()
	x.read(t, 0) // records the export's history, as the manager's history sync does
	c, err := x.d.LogicalConversation(ctx, "server", "side-chat")
	if err != nil || c == nil || c.History == live.History {
		t.Fatalf("the conversation after the export: %+v %v", c, err)
	}
	if _, handled, err := x.s.logicalCall(ctx, "server", "session.watch", json.RawMessage(`{"session_id":"side-chat","since_seq":14}`)); !handled || err != nil {
		t.Fatalf("watch: handled %v: %v", handled, err)
	}
	if w := x.lastWatch(t); w["session_id"] != "target-chat" || w["since_seq"] != float64(8) || w["history"] != "h2:export" {
		t.Fatalf("the node's watch %v", w)
	}
	// The runtime SDK's catch-up for that watch: nothing after line 8, and the source ends at line 5.
	got, sent := x.event(t, `{"session_id":"target-chat","history":"h2:export","from_seq":8,"to_seq":5,"items":[]}`)
	if !sent || got.History != c.History || intValue(got.FromSeq) != 11 || intValue(got.ToSeq) != 11 || len(got.Items) != 0 {
		t.Fatalf("the backlog: sent %v %+v", sent, got)
	}
	got, sent = x.event(t, `{"session_id":"target-chat","history":"h2:export","from_seq":5,"to_seq":6,"items":[{"id":"step6","seq":6,"kind":"text","role":"user","text":"And the way back?"}]}`)
	if !sent || got.History != c.History || intValue(got.FromSeq) != 11 || intValue(got.ToSeq) != 12 || len(got.Items) != 1 || got.Items[0].Seq != 12 {
		t.Fatalf("the next turn's first step: sent %v %+v", sent, got)
	}
}
