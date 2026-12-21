//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const archivePreview = "Header\n<truncated 6144 bytes>\nFooter"

// The generation strings are opaque. Old runtimes did not label compact histories consistently.
func archivedReplyFixture(t *testing.T, sid string) (*Service, *fakeHub, *memHistoryStore, *historyRuntime) {
	t.Helper()
	st := newMemHistoryStore()
	f := newFakeHub().withMachine()
	s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t)}))
	q := proto.Item{ID: "question", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Show the report."}
	answer := proto.Item{ID: "reply", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: archivePreview}
	if err := st.PutConversationPage(t.Context(), db.ConversationPage{
		MachineID: "server", SessionID: sid, History: "old", Revision: 3, ThroughSeq: 2,
		Tail: true, Items: []proto.Item{q, answer},
	}); err != nil {
		t.Fatal(err)
	}
	answer.Text = "Header" + strings.Repeat("x", 6144) + "Footer"
	rt := &historyRuntime{history: "new", items: []proto.Item{q, answer}}
	f.answerNode(DeviceSessionItems, rt.page)
	f.answerNode("session.item", func(_ string, _ json.RawMessage) (any, error) { return answer, nil })
	return s, f, st, rt
}

func TestUnlistedAntigravityHistory(t *testing.T) {
	for _, tc := range []struct{ name, sid string }{
		{"older page", "desktop-" + agyHistoryTestSession},
		{"full item", agyHistoryTestSession},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, st, rt := archivedReplyFixture(t, tc.sid)
			want := rt.items[1]
			if tc.name == "full item" {
				var item proto.Item
				err := s.call(t.Context(), "server", "session.item", map[string]any{"session_id": tc.sid, "item_id": want.ID}, &item)
				if err != nil || item.ID != want.ID || item.Text != want.Text {
					t.Fatalf("full item: id=%q text bytes=%d err=%v", item.ID, len(item.Text), err)
				}
			}
			page := readHistory(t, s, tc.sid, map[string]any{"before_seq": 3, "limit": 1, "lazy_images": true})
			if page.History != "new" || len(page.Items) != 1 || page.Items[0].ID != want.ID || page.Items[0].Text != want.Text {
				t.Fatalf("older page returned generation %q and %d items", page.History, len(page.Items))
			}
			waitFor(t, "the complete durable generation", func() bool {
				h, _ := st.ConversationHistory(t.Context(), "server", tc.sid)
				return h != nil && h.History == "new" && h.TailSeq != nil && *h.TailSeq == 2
			})
			f.mu.Lock()
			f.down = map[string]bool{"server": true}
			f.mu.Unlock()
			reopened := readHistory(t, s, tc.sid, map[string]any{"turns": 1})
			if !reopened.Fallback || len(reopened.Items) != 2 || reopened.Items[0].ID != "question" || reopened.Items[1].Text != want.Text {
				t.Fatalf("offline reopen returned %d items, fallback=%v", len(reopened.Items), reopened.Fallback)
			}
		})
	}
}

func TestArchivedAntigravityKeepsReadableSnapshot(t *testing.T) {
	const sid = "desktop-" + agyHistoryTestSession
	for _, tc := range []struct {
		name   string
		probes int
	}{
		{"frozen", 0}, {"offline", 0}, {"runtime unavailable", 1}, {"same generation", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _, rt := archivedReplyFixture(t, sid)
			ctx := t.Context()
			switch tc.name {
			case "frozen":
				ctx = withFrozenSegmentRead(ctx, "old", 2)
			case "offline":
				f.mu.Lock()
				f.down = map[string]bool{"server": true}
				f.mu.Unlock()
			case "runtime unavailable":
				rt.offline = true
			case "same generation":
				rt.history = "old"
				rt.items[1].Text = archivePreview // An intentional literal in the authoritative text.
			}
			var page historyPage
			if err := s.call(ctx, "server", DeviceSessionItems, map[string]any{"session_id": sid, "turns": 1}, &page); err != nil {
				t.Fatal(err)
			}
			rt.mu.Lock()
			defer rt.mu.Unlock()
			if page.History != "old" || len(page.Items) != 2 || page.Items[1].Text != archivePreview || rt.reads != tc.probes || len(rt.after) != 0 {
				t.Fatalf("history=%q, items=%d, source reads=%d, incremental reads=%v", page.History, len(page.Items), rt.reads, rt.after)
			}
		})
	}
}

func TestArchivedAntigravityFullItemHonorsFrozenSegment(t *testing.T) {
	const sid = "desktop-" + agyHistoryTestSession
	_, f, hist, rt := archivedReplyFixture(t, sid)
	end := 2
	retired := reloadSegment("segment-one", 1, sid, "agy", "agy", "retired")
	retired.SourceHistory, retired.FrozenEnd = "old", &end
	active := reloadSegment("segment-two", 2, "successor", "codex", "codex", "active")
	active.Offset = end
	conv := &db.LogicalConversation{MachineID: "server", SessionID: sid, History: "public", Segments: []logwire.Segment{retired, active}}
	store := &durableLogicalMemStore{
		memLogicalStore: &memLogicalStore{Store: hist, convs: map[[2]string]*db.LogicalConversation{{"server", sid}: conv}},
		memHistoryStore: hist,
	}
	s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return store }, Logf: testLogf(t)}))
	raw, err := s.logicalHistory().FullItem(t.Context(), conv, "session.item", historyParams{ItemID: "reply"})
	if err != nil {
		t.Fatal(err)
	}
	var item proto.Item
	if err := json.Unmarshal(raw, &item); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if item.Text != archivePreview || !item.RetiredSegment || rt.reads != 0 {
		t.Fatalf("frozen item bytes=%d retired=%v source reads=%d", len(item.Text), item.RetiredSegment, rt.reads)
	}
}

func TestArchivedHistoryRepairFencesSourcePages(t *testing.T) {
	const sid = "desktop-" + agyHistoryTestSession
	s, f, st, rt := archivedReplyFixture(t, sid)
	h, err := st.ConversationHistory(t.Context(), "server", sid)
	if err != nil {
		t.Fatal(err)
	}
	f.answerNode(DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
		var p historyParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if p.After == nil {
			return nil, errors.New("expected an incremental read")
		}
		after := *p.After
		switch after {
		case 0:
			return map[string]any{"history": "new", "items": rt.items[:1], "from_seq": 0, "to_seq": 1, "more_after": true}, nil
		case 1:
			return map[string]any{"history": "rewound", "items": rt.items[1:], "from_seq": 1, "to_seq": 2}, nil
		default:
			return nil, errors.New("unexpected cursor")
		}
	})
	if err := s.durableHistory().RetainArchived(t.Context(), st, h, "new"); !errors.Is(err, db.ErrConversationHistoryChanged) {
		t.Fatalf("repair error=%v", err)
	}
	h, err = st.ConversationHistory(t.Context(), "server", sid)
	if err != nil || h == nil || h.History != "new" || h.TailSeq != nil || len(h.Coverage) != 1 || h.Coverage[0].Through != 1 {
		t.Fatalf("unverified tail became durable: %+v %v", h, err)
	}
}

func TestArchivedAntigravityPostgresBackfill(t *testing.T) {
	const sid = "desktop-" + agyHistoryTestSession
	s, _, st, rt := historyFixture(t)
	items := make([]proto.Item, 501)
	for i := range items {
		items[i] = proto.Item{ID: strconv.Itoa(i + 1), Seq: i + 1, Role: "assistant", Kind: proto.KindText, Text: "Report section"}
	}
	last := len(items) - 1
	items[last].Text = archivePreview
	if err := st.PutConversationPage(t.Context(), db.ConversationPage{
		MachineID: "server", SessionID: sid, History: "old", ThroughSeq: len(items), Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
	items[last].Text = "Header" + strings.Repeat("x", 6144) + "Footer"
	rt.mu.Lock()
	rt.items, rt.history = items, "new"
	rt.mu.Unlock()
	page := readHistory(t, s, sid, map[string]any{"limit": 1, "lazy_images": true})
	if page.History != "new" || len(page.Items) != 1 || page.Items[0].Text != items[last].Text {
		t.Fatalf("latest page has generation %q, %d items", page.History, len(page.Items))
	}
	waitFor(t, "both source pages committed", func() bool {
		h, _ := st.ConversationHistory(t.Context(), "server", sid)
		return h != nil && h.History == "new" && h.TailSeq != nil && *h.TailSeq == len(items)
	})
	stored, err := st.ConversationItem(t.Context(), "server", sid, "new", items[last].ID)
	if err != nil || stored == nil || !stored.Complete || stored.Item.Text != items[last].Text {
		t.Fatalf("complete reply missing from the retained tail: %v", err)
	}
}
