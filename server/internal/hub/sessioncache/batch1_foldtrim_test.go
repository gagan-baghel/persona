package sessioncache

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// hub-fold-trim: trimming must never leave an empty cached fold hit that masks a source read, must remove whole
// sequence groups atomically, and must size tail branches, fold tasks and fold change lists.

func TestOversizedSingleSeqGroupFallsBackToSource(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	s := Session{listed: true, rev: 1}
	huge := assistantItem(1, strings.Repeat("x", 5<<20)) // 5 MiB > MaxBytesPerSession 4 MiB

	// A folded limit page carrying one oversized seq group cannot be trimmed to a usable window.
	q := Query{foldWork: true, limit: 80}
	c.Store(k, s, q, latestPage("h", false, huge))

	// The entry must not survive as an emptied shell.
	if c.Len() != 0 {
		t.Fatalf("oversized group must not be cached as an empty entry, len=%d", c.Len())
	}
	// And the fold read must miss (go to source) rather than return an empty hit.
	if p, ok := c.Lookup(k, s, q); ok {
		t.Fatalf("trimmed folded window must miss to source, got %d items", len(p.Items()))
	}
	if p, ok := c.Lookup(k, s, Query{limit: 80}); ok {
		t.Fatalf("trimmed latest window must miss to source, got %d items", len(p.Items()))
	}
}

func TestTrimRemovesWholeSeqGroupAtomically(t *testing.T) {
	var e entry
	e.key = keyOf("m", "s")
	// Group seq 1 holds two items (a line can contain many blocks); together they exceed the per-session budget.
	big := strings.Repeat("y", 2200*1024)
	e.items = []proto.Item{
		assistantItem(1, big),
		{ID: "a1#1", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: big},
		assistantItem(2, "kept"),
	}
	e.coveredTo = 2
	trimLocked(&e)

	for _, it := range e.items {
		if it.Seq == 1 {
			t.Fatal("an oversized seq group must be removed as a whole, not partially")
		}
	}
	if len(e.items) != 1 || e.items[0].Seq != 2 {
		t.Fatalf("the later group must survive, got %+v", e.items)
	}
	if !e.older {
		t.Fatal("trimming must mark older content present")
	}
}

func TestEntryBytesCountBranchesTasksAndChanges(t *testing.T) {
	base := entry{items: []proto.Item{assistantItem(1, "a")}}
	baseBytes := entryBytes(&base)

	withBranches := entry{
		items:        []proto.Item{assistantItem(1, "a")},
		tailBranches: []proto.BranchSummary{{BranchID: "b1", Preview: strings.Repeat("p", 4096)}},
	}
	if got := entryBytes(&withBranches); got <= baseBytes {
		t.Fatal("tail_branches must count toward entry bytes")
	}

	withChanges := entry{
		items: []proto.Item{{
			ID: "f#0", Seq: 2, Role: "assistant", Kind: proto.KindFold,
			Fold: &proto.Fold{Changes: []proto.FoldChange{{Path: strings.Repeat("src/", 200) + "file.go"}}},
		}},
	}
	plain := entry{items: []proto.Item{{ID: "f#0", Seq: 2, Role: "assistant", Kind: proto.KindFold}}}
	if got, want := entryBytes(&withChanges), entryBytes(&plain); got <= want {
		t.Fatalf("fold change list must count toward bytes: %d <= %d", got, want)
	}

	withTasks := entry{
		items: []proto.Item{{
			ID: "f#1", Seq: 3, Role: "assistant", Kind: proto.KindFold,
			Fold: &proto.Fold{Tasks: []proto.FoldTaskSnapshot{{Entries: []proto.FoldTask{
				{ID: "t1", Subject: ptrString(strings.Repeat("task", 500)), Description: ptrString(strings.Repeat("d", 4096))},
			}}}},
		}},
	}
	noTasks := entry{items: []proto.Item{{ID: "f#1", Seq: 3, Role: "assistant", Kind: proto.KindFold}}}
	if got, want := entryBytes(&withTasks), entryBytes(&noTasks); got <= want {
		t.Fatalf("fold tasks must count toward bytes: %d <= %d", got, want)
	}
}

func ptrString(s string) *string { return &s }
