package history

import (
	"encoding/json"
	"testing"
)

func TestHistoryHintJSON(t *testing.T) {
	for _, tc := range []struct {
		raw string
		dst any
	}{
		{`{"unreadable":true,"cached_anchors_allowed":true}`, &HistoryPage{}},
		{`{"local_only":true}`, &HistoryPage{}},
		{`{"monotonic_order":"desc"}`, &HistoryAnchors{}},
		{`{"id":"","history_page_limit":90}`, &ArchiveSource{}},
		{`{}`, &HistoryPage{}},
		{`{}`, &HistoryAnchors{}},
	} {
		if err := json.Unmarshal([]byte(tc.raw), tc.dst); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(tc.dst)
		if err != nil || string(got) != tc.raw {
			t.Fatalf("%s: %s %v", tc.raw, got, err)
		}
	}
}

func TestBoundedHistoryQuery(t *testing.T) {
	for _, tc := range []struct{ request, hint, want int }{
		{0, 0, 0}, {0, 90, 90}, {1, 90, 1}, {50, -1, 50}, {999, 300, 200}, {999, 90, 90},
	} {
		if q := (HistoryQuery{Limit: tc.request}).Bounded(tc.hint); q.Limit != tc.want {
			t.Fatalf("%+v: got %d", tc, q.Limit)
		}
	}
}
