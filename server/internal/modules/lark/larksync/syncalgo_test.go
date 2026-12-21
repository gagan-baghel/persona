package larksync

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/larksyncwire"
)

// Expiring before reservation costs nothing. Once a request has reserved a
// token, interrupting its wait must leave that debt with the binding.
func TestLimiterInterruptedReservations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLimiter(time.Now)
		l.rates = map[string]float64{famSearch: 1}
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		if err := l.wait(cancelled, famSearch, sleepCtx); err != context.Canceled {
			t.Fatal(err)
		}
		if d := l.reserve(famSearch); d != 0 {
			t.Fatalf("cancelled request cost %v", d)
		}
		ctx, stop := context.WithTimeout(t.Context(), 250*time.Millisecond)
		defer stop()
		if err := l.wait(ctx, famSearch, sleepCtx); err != context.DeadlineExceeded {
			t.Fatalf("wait returned %v", err)
		}
		if d := l.reserve(famSearch); d != 1750*time.Millisecond {
			t.Fatalf("remaining debt after timeout = %v", d)
		}
	})
}

func TestLinkedQueueReplay(t *testing.T) {
	const before = `{"auth_epoch":"a","items":[{"token":"d","obj_type":"docx","alias":"w","status":"forbidden","retry_after":42,"attempts":1},{"token":"s","obj_type":"sheet","message_at":1}]}`
	const after = `{"auth_epoch":"a","items":[{"token":"s","obj_type":"sheet","message_at":1},{"token":"d","obj_type":"docx","alias":"w","status":"forbidden","retry_after":42,"attempts":1},{"token":"b","obj_type":"doc","message_at":99,"backfill":true}]}`
	s := NewSyncer(nil, nil)
	add := []larksyncwire.PendingLinkCandidate{
		{Token: "w", ObjType: "wiki"},
		{Token: "b", ObjType: "doc", MessageAt: time.Unix(99, 0)},
	}
	got, n := s.MergePendingLinks(before, add)
	if n != 1 || got != after {
		t.Fatalf("merged %d links into %s", n, got)
	}
	if replay, n := s.MergePendingLinks(got, add); n != 0 || replay != after {
		t.Fatalf("replayed %d links into %s", n, replay)
	}
}

func TestLiveLinkCompaction(t *testing.T) {
	r := &run{pendingLinks: map[string]*pendingLink{}}
	r.upsertPendingLink(pendingLink{Token: "d", ObjType: "docx", Alias: "w", Backfill: true,
		Entries: []string{"wiki", "drive", "drive"}, Signals: []string{"viewed"},
		Status: linkStatusForbidden, LastAttemptAt: 12, RetryAfter: 50}, false)
	if !r.upsertPendingLink(pendingLink{Token: "w", ObjType: "wiki", MessageAt: 13}, true) {
		t.Fatal("live wiki alias did not update the queued document")
	}
	got := r.pendingLinks["d"]
	if len(r.pendingLinks) != 1 || !r.pendingLinksDirty || got.Backfill || got.RetryAfter != 0 ||
		!slices.Equal(got.Entries, []string{"message_link", "drive", "wiki"}) ||
		!slices.Equal(got.Signals, []string{"mentions", "viewed"}) {
		t.Fatalf("merged document = %+v", got)
	}
}
