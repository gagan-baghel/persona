package historyread

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhistory"
	"github.com/nwverse/persona/server/internal/sessionhistory/historywire"
)

var base = time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)

// item makes an item of source src at minute m before base.
func item(src string, m int, id string) sessionhistory.Item[string] {
	return sessionhistory.NewItem(sessionhistory.NewKey(base.Add(-time.Duration(m)*time.Minute).UnixMilli(), src+"\x00"+id), src+"/"+id)
}

// pager is a source with its own (offset) cursor, newest first, answering at most each page's limit.
func pager(all []sessionhistory.Item[string]) Fetch[string] {
	all = sessionhistory.Sorted(all)
	return func(_ context.Context, q historywire.Query, cursor string) (Page[string], error) {
		var in []sessionhistory.Item[string]
		for _, it := range all {
			if it.Key.Millis >= q.Since.UnixMilli() && it.Key.Millis < q.Until.UnixMilli() {
				in = append(in, it)
			}
		}
		from, _ := strconv.Atoi(cursor)
		to := min(len(in), from+q.Limit)
		page := Page[string]{items: in[from:to], complete: true}
		if to < len(in) {
			page.next = strconv.Itoa(to)
		}
		return page, nil
	}
}

// Several sources merged page by page, each paged with its own cursor: every item once, in order, whatever the
// page size, ties on the same millisecond included.
func TestHistoryCollectAndMergeListEverySourceInFull(t *testing.T) {
	var sources [][]sessionhistory.Item[string]
	want := 0
	for s, n := range []int{450, 3, 0, 120} {
		var list []sessionhistory.Item[string]
		for i := 0; i < n; i++ {
			list = append(list, item(fmt.Sprint("src", s), i/5+s, fmt.Sprintf("%04d", i))) // five share each minute
		}
		sources = append(sources, list)
		want += n
	}
	q, _ := historywire.Parse(base.Add(-90*24*time.Hour).Format(time.RFC3339), base.Add(time.Minute).Format(time.RFC3339), "", 50, base)
	for _, limit := range []int{1, 7, 50, 500} {
		q.Limit = limit
		var got []sessionhistory.Item[string]
		q.After = nil
		for page := 0; ; page++ {
			if page > 1000 {
				t.Fatal("no last page")
			}
			var parts []sessionhistory.Part[string]
			for _, list := range sources {
				part, complete, err := Collect(context.Background(), pager(list), q)
				if err != nil || !complete {
					t.Fatal(err, complete)
				}
				parts = append(parts, part)
			}
			items, next := sessionhistory.Merge(parts, limit)
			if len(items) == 0 && next != nil {
				t.Fatal("an empty page that says there is more")
			}
			got = append(got, items...)
			if next == nil {
				break
			}
			q.After = &historywire.Cursor{T: next.Millis, K: next.Name}
		}
		if len(got) != want {
			t.Fatalf("limit %d: %d items, want %d", limit, len(got), want)
		}
		seen := map[string]bool{}
		for i, it := range got {
			if seen[it.V] {
				t.Fatalf("limit %d: %s twice", limit, it.V)
			}
			seen[it.V] = true
			if i > 0 && !got[i-1].Key.Before(it.Key) {
				t.Fatalf("limit %d: out of order at %d", limit, i)
			}
		}
	}
}

// A source that never ends its pages is read a bounded number of times and said to have more.
func TestHistoryCollectIsBounded(t *testing.T) {
	calls := 0
	fetch := func(_ context.Context, q historywire.Query, cursor string) (Page[string], error) {
		calls++
		return Page[string]{next: fmt.Sprint(calls)}, nil
	}
	q, _ := historywire.Parse("2026-08-21T00:00:00Z", "", "", 10, base)
	part, _, err := Collect(context.Background(), fetch, q)
	if err != nil || !part.More || calls != collectPages {
		t.Fatalf("calls %d more %v err %v", calls, part.More, err)
	}
}

// Collect keeps how far a source read when every row past its last item was left out, over its bounded pages.
func TestHistoryCollectReachesPastRowsLeftOut(t *testing.T) {
	calls := 0
	fetch := func(_ context.Context, q historywire.Query, cursor string) (Page[string], error) {
		calls++
		k := item("a", calls, "x").Key
		return Page[string]{next: fmt.Sprint(calls), reached: &k}, nil
	}
	q, _ := historywire.Parse("2026-08-21T00:00:00Z", "", "", 10, base)
	part, _, err := Collect(context.Background(), fetch, q)
	if err != nil || !part.More || len(part.Items) != 0 || part.Reached == nil || *part.Reached != item("a", collectPages, "x").Key {
		t.Fatalf("more %v items %d reached %v err %v", part.More, len(part.Items), part.Reached, err)
	}
}
