package sessionhistory_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/sessionhistory"
)

func item(src string, minute int, id string) sessionhistory.Item[string] {
	return sessionhistory.NewItem(sessionhistory.NewKey(-int64(minute)*60000, src+"\x00"+id), src+"/"+id)
}

func TestHistoryStableOrder(t *testing.T) {
	key := sessionhistory.NewKey(100, "b")
	a := sessionhistory.After([]sessionhistory.Item[string]{
		sessionhistory.NewItem(key, "first"),
		sessionhistory.NewItem(key, "second"),
	}, nil)
	b := sessionhistory.After([]sessionhistory.Item[string]{
		sessionhistory.NewItem(sessionhistory.NewKey(101, "z"), "newer"),
		sessionhistory.NewItem(sessionhistory.NewKey(100, "a"), "smaller"),
		sessionhistory.NewItem(key, "third"),
	}, nil)
	got, next := sessionhistory.Merge([]sessionhistory.Part[string]{a, b}, 5)
	if len(got) != 5 || next != nil {
		t.Fatalf("got %v next %v", got, next)
	}
	for i, want := range []string{"newer", "smaller", "first", "second", "third"} {
		if got[i].V != want {
			t.Fatalf("at %d: got %q, want %q", i, got[i].V, want)
		}
	}
}

// A source with more stops the merged page at its last item: what it has beyond may be newer than another source's.
func TestHistoryMergeStopsAtAPartWithMore(t *testing.T) {
	a := sessionhistory.After([]sessionhistory.Item[string]{item("a", 1, "1"), item("a", 5, "2")}, nil)
	a.More = true
	b := sessionhistory.After([]sessionhistory.Item[string]{item("b", 2, "1"), item("b", 6, "2"), item("b", 9, "3")}, nil)
	items, next := sessionhistory.Merge([]sessionhistory.Part[string]{a, b}, 10)
	if len(items) != 3 || items[2].V != "a/2" || next == nil || *next != items[2].Key {
		t.Fatalf("got %v next %v", items, next)
	}
	items, next = sessionhistory.Merge([]sessionhistory.Part[string]{b}, 10)
	if len(items) != 3 || next != nil {
		t.Fatalf("all of a part without more, no next: %v %v", items, next)
	}
}

// A source whose rows read so far were all left out (Reached past its last item, or no item at all) stops the merged
// page at how far it read: another source's older rows wait, and an empty page still carries the cursor on.
func TestHistoryMergeStopsWhereAPartWithMoreReached(t *testing.T) {
	reached := item("a", 4, "x").Key
	var a sessionhistory.Part[string]
	a.More, a.Reached = true, &reached
	b := sessionhistory.After([]sessionhistory.Item[string]{item("b", 2, "1"), item("b", 6, "2")}, nil)
	items, next := sessionhistory.Merge([]sessionhistory.Part[string]{a, b}, 10)
	if len(items) != 1 || items[0].V != "b/1" || next == nil || *next != items[0].Key {
		t.Fatalf("stopped at a's reach: got %v next %v", items, next)
	}
	items, next = sessionhistory.Merge([]sessionhistory.Part[string]{a}, 10)
	if len(items) != 0 || next == nil || *next != reached {
		t.Fatalf("an empty page goes on from where a reached: %v %v", items, next)
	}
}
