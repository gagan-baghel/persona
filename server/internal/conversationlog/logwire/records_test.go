package logwire

import (
	"encoding/json"
	"testing"
)

func TestHistoryRecordGoldens(t *testing.T) {
	for _, tc := range []struct {
		record any
		raw    string
	}{
		{&Segment{}, `{"id":"one","ordinal":1,"machine_id":"m","session_id":"s","engine":"e","source_history":"","source_revision":0,"offset":0,"state":"active"}`},
		{&Segment{}, `{"launcher":"l","model":"a","effort":"high","permission_mode":"ask","id":"two","ordinal":2,"machine_id":"m","session_id":"s","engine":"e","source_history":"h","source_revision":42,"offset":5,"frozen_end":0,"state":"retired","close_pending":true}`},
		{&Item{}, `{"Item":{"id":"r","seq":1,"role":"user","kind":"text"},"Complete":true,"SourceBytes":46}`},
		{&[]Range{}, `null`},
		{&[]Range{}, `[]`},
		{&[]Range{}, `[{"from":0,"through":0},{"from":2,"through":7}]`},
	} {
		if err := json.Unmarshal([]byte(tc.raw), tc.record); err != nil {
			t.Fatal(err)
		}
		if got, err := json.Marshal(tc.record); err != nil || string(got) != tc.raw {
			t.Fatalf("re-encoded %s as %s (%v)", tc.raw, got, err)
		}
	}
}

func TestSegmentSourceItemID(t *testing.T) {
	first := Segment{ID: "a", Ordinal: 1}
	next := Segment{ID: "b", Ordinal: 2}
	for _, s := range []Segment{first, next} {
		if id, ok := s.SourceItemID(s.ItemID("row:1")); !ok || id != "row:1" {
			t.Fatalf("segment %q resolved %q, ok=%v", s.ID, id, ok)
		}
	}
	if _, ok := first.SourceItemID(next.ItemID("row")); ok {
		t.Fatal("first segment claimed a scoped ID")
	}
	for _, id := range []string{"row", "segment:c:row", "segment:b:"} {
		if _, ok := next.SourceItemID(id); ok {
			t.Errorf("second segment claimed %q", id)
		}
	}
}
