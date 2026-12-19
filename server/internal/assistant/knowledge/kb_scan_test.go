package knowledge

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
)

// The archive lane's steps that look at every chat or project (compression, project rewrites, finished projects) run
// at most every kbScanEvery, not at every kick (#21952): a chat that became due right after a scan waits for the scan
// kbScanEvery later. A scan that stopped at its cap with chats left runs again at the next round, so a catch-up is not
// slowed down.
func TestKBArchiveLaneScansAtMostEveryScanEvery(t *testing.T) {
	s := newKBService(t, newFakeHub())
	e := kbEng(t, s)
	e.Model = lanesModel{} // a chat with nothing new to read is settled without a model call (Pending back to 0)
	ctx := context.Background()
	old := time.Now().Add(-time.Hour)
	due := func(id string) {
		t.Helper()
		if err := e.Store.PutChat(&kb.Chat{ID: id, Name: id, Pending: 1, Created: old, LastAt: old}); err != nil {
			t.Fatal(err)
		}
	}
	pending := func(ids ...string) int {
		t.Helper()
		n := 0
		for _, id := range ids {
			c, ok := e.Store.Chat(id)
			if !ok {
				t.Fatalf("chat %s is gone", id)
			}
			n += c.Pending
		}
		return n
	}
	var ids []string
	for i := range kbCompressMax + 1 {
		ids = append(ids, fmt.Sprintf("c%02d", i))
		due(ids[i])
	}
	r := &Rounds{}
	s.kbArchiveLane(ctx, e, r)
	if left := pending(ids...); left != 1 || r.scan.last.IsZero() || !r.scan.more {
		t.Fatalf("first run: %d chat(s) left (want 1, the cap is %d), scanned %v, more %v", left, kbCompressMax, !r.scan.last.IsZero(), r.scan.more)
	}
	s.kbArchiveLane(ctx, e, r) // the next kick: the last scan stopped at its cap
	if left := pending(ids...); left != 0 || r.scan.more {
		t.Fatalf("after the cap: %d chat(s) left, more %v; want 0, false", left, r.scan.more)
	}
	due("late")
	s.kbArchiveLane(ctx, e, r) // the next kick, within kbScanEvery of the last scan
	if pending("late") != 1 {
		t.Fatal("scanned every chat again at the next kick")
	}
	r.scan.last = r.scan.last.Add(-kbScanEvery)
	s.kbArchiveLane(ctx, e, r)
	if pending("late") != 0 {
		t.Fatalf("did not scan %s after the last scan", kbScanEvery)
	}
}

// Without a model compression does nothing and the same chats stay due: a cap reached then is no work left, or every
// round would scan the archive again.
func TestKBArchiveLaneNoModelIsNoWorkLeft(t *testing.T) {
	s := newKBService(t, newFakeHub())
	e := kbEng(t, s)
	e.Model, e.ModelFor = nil, nil
	old := time.Now().Add(-time.Hour)
	for i := range kbCompressMax + 2 {
		if err := e.Store.PutChat(&kb.Chat{ID: fmt.Sprintf("c%02d", i), Pending: 1, Created: old, LastAt: old}); err != nil {
			t.Fatal(err)
		}
	}
	r := &Rounds{}
	s.kbArchiveLane(context.Background(), e, r)
	if r.scan.last.IsZero() || r.scan.more || r.scan.due(time.Now()) {
		t.Fatalf("scanned %v, more %v, due again %v; want true, false, false", !r.scan.last.IsZero(), r.scan.more, r.scan.due(time.Now()))
	}
}

// The topics lane runs at most every kbScanEvery (finding what to distill reads every chat's and project's files), at
// once on its first round, and at the next round when a step used all its calls.
func TestKBTopicsLaneRunsAtMostEveryScanEvery(t *testing.T) {
	s := newKBService(t, newFakeHub())
	e := kbEng(t, s)
	ctx := context.Background()
	r := &kbScans{}
	if !s.kbTopicsLane(ctx, e, r) || r.last.IsZero() {
		t.Fatal("the first round did not run the topics lane")
	}
	if s.kbTopicsLane(ctx, e, r) {
		t.Fatal("ran again at the next kick")
	}
	r.more = true
	if !s.kbTopicsLane(ctx, e, r) || r.more {
		t.Fatalf("work was left and it waited, or found more with nothing to do (more %v)", r.more)
	}
	r.last = r.last.Add(-kbScanEvery)
	if !s.kbTopicsLane(ctx, e, r) {
		t.Fatalf("did not run %s after its last run", kbScanEvery)
	}
	// The loop's lanes have it.
	var lane *Lane
	for _, l := range s.LaneSet(&Rounds{}).lanes {
		if l.name == "topics" {
			lane = l
		}
	}
	if lane == nil {
		t.Fatal("the knowledge base has no topics lane")
	}
}
