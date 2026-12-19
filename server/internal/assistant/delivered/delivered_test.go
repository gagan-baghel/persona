package delivered

import (
	"testing"
	"time"
)

func TestOf(t *testing.T) {
	tests := []struct {
		name string
		f    Facts
		want level
	}{
		{name: "empty open", f: Facts{}, want: levelNone},
		{name: "supervisor accepted user check", f: Facts{userCheck: true}, want: levelDelivered},
		{name: "closed wins over stale user check", f: Facts{done: true, userCheck: true}, want: levelSatisfied},
		{name: "done only", f: Facts{done: true}, want: levelSatisfied},
		{name: "cancelled excluded", f: Facts{userCheck: true, cancelled: true}, want: levelNone},
		{name: "start error excluded", f: Facts{userCheck: true, startError: "boom"}, want: levelNone},
		{name: "cancelled done", f: Facts{done: true, cancelled: true}, want: levelNone},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := of(tc.f); got != tc.want {
				t.Fatalf("of() = %v, want %v", got, tc.want)
			}
			if want := tc.want == levelDelivered; PendingOwnerCheck(tc.f) != want {
				t.Fatalf("PendingOwnerCheck() = %v, want %v for %+v", PendingOwnerCheck(tc.f), want, tc.f)
			}
		})
	}
}

func TestRoundStampTruncatesMicrosecondsAndZero(t *testing.T) {
	if got := RoundStamp(time.Time{}); got != "" {
		t.Fatalf("zero stamp = %q, want empty", got)
	}
	at := time.Date(2026, 12, 12, 3, 4, 5, 123456789, time.UTC)
	if got := RoundStamp(at); got != "2026-12-12T03:04:05.123456Z" {
		t.Fatalf("RoundStamp() = %q", got)
	}
}

func TestAdvisory(t *testing.T) {
	checkAt := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)
	open := Edge{id: "open", title: "Open work", facts: Facts{}}
	done := Edge{id: "done", title: "Closed", facts: Facts{done: true}}
	uc := Edge{id: "uc", title: "Owner check", facts: Facts{userCheck: true}, checkAt: checkAt}

	t.Run("all terminal stays silent", func(t *testing.T) {
		if _, _, ok := Advisory([]Edge{done}, time.Time{}); ok {
			t.Fatal("all satisfied must not raise a delivered advisory")
		}
	})
	t.Run("one user check plus done emits stable key", func(t *testing.T) {
		prereqs, key, ok := Advisory([]Edge{uc, done}, time.Time{})
		if !ok || len(prereqs) != 1 || prereqs[0].ID() != "uc" {
			t.Fatalf("Advisory() = %+v %q %v", prereqs, key, ok)
		}
		want := KeyPrefix + "done,uc@uc:uc@2026-12-12T02:00:00Z"
		if key != want {
			t.Fatalf("key = %q, want %q", key, want)
		}
		// Order independence.
		if _, key2, _ := Advisory([]Edge{done, uc}, time.Time{}); key2 != key {
			t.Fatalf("key not order-independent: %q vs %q", key2, key)
		}
	})
	t.Run("open edge blocks", func(t *testing.T) {
		if _, _, ok := Advisory([]Edge{uc, open}, time.Time{}); ok {
			t.Fatal("an unresolved open prerequisite must block the advisory")
		}
	})
	t.Run("cancelled and failed edges block", func(t *testing.T) {
		cancelled := Edge{id: "c", facts: Facts{userCheck: true, cancelled: true}}
		failed := Edge{id: "f", facts: Facts{userCheck: true, startError: "boom"}}
		if _, _, ok := Advisory([]Edge{uc, cancelled}, time.Time{}); ok {
			t.Fatal("cancelled edge must block")
		}
		if _, _, ok := Advisory([]Edge{uc, failed}, time.Time{}); ok {
			t.Fatal("failed edge must block")
		}
	})
	t.Run("reopen rotates key", func(t *testing.T) {
		reopened := time.Date(2026, 12, 12, 4, 0, 0, 0, time.UTC)
		_, key, ok := Advisory([]Edge{uc}, reopened)
		if !ok || key == KeyPrefix+"uc@uc:uc@2026-12-12T02:00:00Z" {
			t.Fatalf("reopen did not rotate key: %q ok=%v", key, ok)
		}
	})
}
