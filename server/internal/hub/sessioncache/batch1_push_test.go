package sessioncache

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// hub-push-end: an intermediate catch-up frame (batchMore true while the client-facing moreAfter is false) must
// update rows but never claim the window complete. The two flags are independent; every combination is pinned.

func TestPushEndFlagsTable(t *testing.T) {
	cases := []struct {
		name      string
		moreAfter bool
		batchMore bool
		wantAtEnd bool
	}{
		{"terminal both false", false, false, true},
		{"client more only", true, false, false},
		{"internal batch continuation only (SDK intermediate page)", false, true, false},
		{"capped last batch both true", true, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c Cache
			k := keyOf("m", "s")
			s := Session{listed: true, rev: 1}
			c.ApplyPushFrame(k, s, Span{history: "h", fromSeq: ptr(0), toSeq: ptr(2)},
				tc.moreAfter, tc.batchMore, nil, []proto.Item{userItem(1, "q"), assistantItem(2, "a")})
			c.mu.Lock()
			e := c.entries[k]
			atEnd := e != nil && e.atEnd
			c.mu.Unlock()
			if atEnd != tc.wantAtEnd {
				t.Fatalf("atEnd=%v want %v (moreAfter=%v batchMore=%v)", atEnd, tc.wantAtEnd, tc.moreAfter, tc.batchMore)
			}
			// A latest turn lookup only hits when the frame proved the end.
			_, hit := c.Lookup(k, s, Query{turns: 2})
			if tc.wantAtEnd && !hit {
				t.Fatal("terminal frame should serve the latest window")
			}
			if !tc.wantAtEnd && hit {
				t.Fatal("non-terminal frame must not serve a complete latest window")
			}
		})
	}
}

func TestPushIntermediateBatchThenTerminalCompletes(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	s := Session{listed: true, rev: 1}

	// First page: SDK withholds client more_after but batch_more is true.
	c.ApplyPushFrame(k, s, Span{history: "h", fromSeq: ptr(0), toSeq: ptr(2)},
		false, true, nil, []proto.Item{userItem(1, "q"), assistantItem(2, "a")})
	if _, ok := c.Lookup(k, s, Query{turns: 2}); ok {
		t.Fatal("intermediate batch must not claim the transcript end")
	}

	// Terminal frame.
	c.ApplyPushFrame(k, s, Span{history: "h", fromSeq: ptr(2), toSeq: ptr(4)},
		false, false, nil, []proto.Item{userItem(3, "q2"), assistantItem(4, "a2")})
	got, ok := c.Lookup(k, s, Query{turns: 2})
	if !ok || len(got.Items()) != 4 {
		t.Fatalf("terminal push must complete the window: ok=%v items=%d", ok, len(got.Items()))
	}
}

func TestPushIntermediateFrameKeepsExistingEntryIncomplete(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	s := Session{listed: true, rev: 1}
	c.Store(k, s, Query{turns: 2}, latestPage("h", false, userItem(1, "q"), assistantItem(2, "a")))

	c.ApplyPushFrame(k, s, Span{history: "h", fromSeq: ptr(2), toSeq: ptr(4)},
		false, true, nil, []proto.Item{userItem(3, "q2"), assistantItem(4, "a2")})
	if _, ok := c.Lookup(k, s, Query{turns: 2}); ok {
		t.Fatal("a continuing catch-up frame must clear the prior end claim")
	}

	c.ApplyPushFrame(k, s, Span{history: "h", fromSeq: ptr(4), toSeq: ptr(6)},
		true, true, nil, []proto.Item{userItem(5, "q3"), assistantItem(6, "a3")})
	if _, ok := c.Lookup(k, s, Query{turns: 2}); ok {
		t.Fatal("a frame advertising more_after must not claim the end")
	}
}

func TestPushCommittedWatermarkMissingVsExplicitZero(t *testing.T) {
	// Missing watermark: the push must not invent a commit floor.
	var cNil Cache
	k1 := keyOf("m", "nil")
	s := Session{listed: true, rev: 1}
	cNil.ApplyPushFrame(k1, s, Span{history: "h", fromSeq: ptr(0), toSeq: ptr(10)},
		false, false, nil, []proto.Item{assistantItem(10, "proj")})
	cNil.mu.Lock()
	eNil := cNil.entries[k1]
	cNil.mu.Unlock()
	if eNil.committedToSeq != nil || eNil.projectionFrontierSet {
		t.Fatalf("missing committed_to_seq must leave the watermark unset: %+v", eNil.committedToSeq)
	}

	// Explicit zero is a real proof distinct from absent: it records floor 0 and initializes the frontier.
	var cZero Cache
	k2 := keyOf("m", "zero")
	zero := 0
	cZero.ApplyPushFrame(k2, s, Span{history: "h", fromSeq: ptr(0), toSeq: ptr(10)},
		false, false, &zero, []proto.Item{assistantItem(10, "proj")})
	cZero.mu.Lock()
	eZero := cZero.entries[k2]
	cZero.mu.Unlock()
	if eZero.committedToSeq == nil || *eZero.committedToSeq != 0 {
		t.Fatalf("explicit committed_to_seq=0 must be recorded, got %+v", eZero.committedToSeq)
	}
	if !eZero.projectionFrontierSet || eZero.projectionFrontier != 0 {
		t.Fatalf("explicit zero must initialize the replaced frontier to 0, got set=%v frontier=%d",
			eZero.projectionFrontierSet, eZero.projectionFrontier)
	}

	// A later positive watermark must advance monotonically from the explicit zero.
	three := 3
	cZero.ApplyPushFrame(k2, s, Span{history: "h", fromSeq: ptr(10), toSeq: ptr(12)},
		false, false, &three, []proto.Item{assistantItem(11, "a"), assistantItem(12, "b")})
	cZero.mu.Lock()
	eZero = cZero.entries[k2]
	cZero.mu.Unlock()
	if eZero.committedToSeq == nil || *eZero.committedToSeq != 3 {
		t.Fatalf("watermark should advance 0 -> 3, got %+v", eZero.committedToSeq)
	}
}

func TestPushPropagatesCommittedWatermark(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	s := Session{listed: true, rev: 1}
	commit := 3
	c.ApplyPushFrame(k, s, Span{history: "h", fromSeq: ptr(0), toSeq: ptr(10)},
		false, false, &commit, []proto.Item{assistantItem(10, "proj")})

	c.mu.Lock()
	e := c.entries[k]
	c.mu.Unlock()
	if e == nil || e.committedToSeq == nil || *e.committedToSeq != 3 {
		t.Fatalf("push must record committed_to_seq, got %+v", e)
	}
	if !e.projectionFrontierSet || e.projectionFrontier != 3 {
		t.Fatalf("push watermark must initialize the replaced frontier to 3, got set=%v frontier=%d", e.projectionFrontierSet, e.projectionFrontier)
	}
}
