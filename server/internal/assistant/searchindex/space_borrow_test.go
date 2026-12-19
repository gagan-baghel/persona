package searchindex

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/aisearch"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/spaceborrow"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// borrowStore keeps the rows the index writes.
type borrowStore struct {
	searchStore
	rows  []db.SearchItemRow
	after int
}

func (s *borrowStore) PutSearchItems(_ context.Context, _, _, _ string, afterSeq int, items []db.SearchItemRow, _ bool) error {
	s.rows, s.after = append(s.rows, items...), afterSeq
	return nil
}

// ownerLinesHost records the items the owner's lines are taken from.
type ownerLinesHost struct {
	*fakeHost
	items []proto.Item
}

func (h *ownerLinesHost) OwnerLines(_ context.Context, _ proto.Session, _ []db.SearchItemRow, items []proto.Item) {
	h.items = append(h.items, items...)
}

// A turn that holds a private space's one-time borrow never enters chat search: neither the owner's question nor the
// reply, whose words come from the space (#29609). The cursor still moves past it, so it is not read again.
func TestSearchSkipsABorrowTurn(t *testing.T) {
	const word = "hypertension-reading-162"
	h := &ownerLinesHost{fakeHost: &fakeHost{FakeBase: platformtest.NewBase(t)}}
	c := New(h)
	c.search.init()
	c.search.fetch = func(context.Context, string, string, int) (searchPage, error) {
		return searchPage{History: "h", Items: []proto.Item{
			{Seq: 1, Role: "user", Kind: proto.KindText, Text: "plan my week"},
			{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Here is a plan."},
			{Seq: 3, Role: "user", Kind: proto.KindText, Text: "what did my health notes say about " + word},
			{Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t1", ToolName: "conversation_read"},
			{Seq: 5, Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1", Text: spaceborrow.Envelope("b1", "health", 2, word)},
			{Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "They mention " + word},
			{Seq: 7, Role: "user", Kind: proto.KindText, Text: "book a table"},
			{Seq: 8, Role: "assistant", Kind: proto.KindText, Text: "Booked."},
		}}, nil
	}
	st := &borrowStore{}
	cur, done, err := c.searchRead(context.Background(), st, proto.Session{MachineID: "server", SessionID: "main-search-borrow"}, searchCursor{}, false)
	if err != nil || !done {
		t.Fatalf("read: done=%v err=%v", done, err)
	}
	var seqs []int
	for _, r := range st.rows {
		if strings.Contains(r.Body, word) || strings.Contains(r.Body, "health notes") {
			t.Fatalf("a borrow turn row was indexed: %+v", r)
		}
		seqs = append(seqs, r.Seq)
	}
	if len(seqs) != 4 || seqs[0] != 1 || seqs[3] != 8 {
		t.Fatalf("indexed seqs %v, want the turns before and after the borrow", seqs)
	}
	if cur.afterSeq != 8 || st.after != 8 {
		t.Fatalf("cursor %d (stored %d), want 8: past the skipped turn", cur.afterSeq, st.after)
	}
	for _, it := range h.items {
		if strings.Contains(it.Text, word) {
			t.Fatalf("the owner's lines were given a borrow turn item: %+v", it)
		}
	}
}

// The cursor's mark over a whole page is aisearch.IndexRows' last and live, whether or not a turn was skipped and
// whether the page is committed, live or both (#29637).
func TestSearchMarkMatchesIndexRows(t *testing.T) {
	t.Parallel()
	committed := func(n int) *int { return &n }
	page := []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: "plan my week"},
		{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Here is a plan."},
		{Seq: 3, Role: "user", Kind: proto.KindText, Text: "what did my health notes say"},
		{Seq: 4, Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1", Text: spaceborrow.Envelope("m1", "health", 2, "x")},
		{Seq: 5, Role: "assistant", Kind: proto.KindText, Text: "They mention x"},
		{Seq: 6, Role: "user", Kind: proto.KindText, Text: "book a table"},
		{Seq: 7, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t2", ToolName: "booking"},
		{Seq: 9, Role: "assistant", Kind: proto.KindText, Text: "Booked."},
	}
	pages := map[string][]proto.Item{
		"empty":          nil,
		"whole":          page,
		"no text rows":   {page[6]},
		"out of order":   {page[7], page[0], page[5]},
		"borrow at tail": page[2:5],
	}
	for name, items := range pages {
		for _, c := range []*int{nil, committed(0), committed(4), committed(8), committed(9), committed(100)} {
			_, wantLast, wantLive := aisearch.IndexRows(items, c)
			if last, live := searchMark(items, c); last != wantLast || live != wantLive {
				t.Errorf("%s, committed %v: mark (%d, %v), IndexRows (%d, %v)", name, c, last, live, wantLast, wantLive)
			}
		}
	}
}

// The cursor moves past the whole page, as it did before the mark was taken without IndexRows: a borrow turn in the
// middle or at the tail of the page, committed or live, never holds it back or pushes it past committed (#29637).
func TestSearchCursorPassesSkippedTurns(t *testing.T) {
	t.Parallel()
	committed := func(n int) *int { return &n }
	turn := func(seq int, q string) []proto.Item {
		return []proto.Item{
			{Seq: seq, Role: "user", Kind: proto.KindText, Text: q},
			{Seq: seq + 1, Role: "assistant", Kind: proto.KindText, Text: "Sure."},
		}
	}
	borrow := func(seq int) []proto.Item {
		return []proto.Item{
			{Seq: seq, Role: "user", Kind: proto.KindText, Text: "what did my health notes say"},
			{Seq: seq + 1, Role: "user", Kind: proto.KindToolResult, ToolUseID: "t", Text: spaceborrow.Envelope("c", "health", 2, "secret")},
			{Seq: seq + 2, Role: "assistant", Kind: proto.KindText, Text: "They mention secret"},
		}
	}
	join := func(parts ...[]proto.Item) []proto.Item {
		var out []proto.Item
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	cases := []struct {
		name      string
		items     []proto.Item
		committed *int
		more      bool
		after     int
		rows      int
		pages     int // the page itself, and the empty one after it when the cursor goes on
	}{
		{"no skip", join(turn(1, "a"), turn(3, "b")), nil, false, 4, 4, 1},
		{"skip middle", join(turn(1, "a"), borrow(3), turn(6, "b")), nil, false, 7, 4, 1},
		{"skip tail", join(turn(1, "a"), borrow(3)), nil, false, 5, 2, 1},
		{"skip tail, live after it", join(turn(1, "a"), borrow(3), turn(6, "b")), committed(5), true, 5, 2, 1},
		{"skip middle, live inside it", join(turn(1, "a"), borrow(3), turn(6, "b")), committed(3), true, 3, 2, 1},
		{"skip tail, all committed, more", join(turn(1, "a"), borrow(3)), committed(5), true, 5, 2, 2},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, wantLast, _ := aisearch.IndexRows(tc.items, tc.committed)
			if wantLast != tc.after {
				t.Fatalf("case wants cursor %d, IndexRows over the page says %d", tc.after, wantLast)
			}
			c := New(&fakeHost{FakeBase: platformtest.NewBase(t)})
			c.search.init()
			fetched := 0
			c.search.fetch = func(context.Context, string, string, int) (searchPage, error) {
				fetched++
				if fetched > 1 {
					return searchPage{History: "h"}, nil
				}
				return searchPage{History: "h", Items: tc.items, MoreAfter: tc.more, CommittedToSeq: tc.committed}, nil
			}
			st := &borrowStore{}
			session := proto.Session{MachineID: "server", SessionID: "main-search-mark-" + string(rune('a'+i))}
			cur, done, err := c.searchRead(context.Background(), st, session, searchCursor{}, false)
			if err != nil || !done || fetched != tc.pages {
				t.Fatalf("read: done=%v err=%v after %d pages, want done after %d", done, err, fetched, tc.pages)
			}
			if cur.afterSeq != tc.after || st.after < tc.after {
				t.Fatalf("cursor %d (stored %d), want %d", cur.afterSeq, st.after, tc.after)
			}
			if len(st.rows) != tc.rows {
				t.Fatalf("indexed %d rows, want %d", len(st.rows), tc.rows)
			}
			for _, r := range st.rows {
				if strings.Contains(r.Body, "secret") || strings.Contains(r.Body, "health notes") {
					t.Fatalf("a borrow turn row was indexed: %+v", r)
				}
			}
		})
	}
}
