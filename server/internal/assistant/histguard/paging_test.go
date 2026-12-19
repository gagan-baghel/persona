package histguard

import (
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestLogicalPageLimit(t *testing.T) {
	cases := []struct {
		name       string
		hasThrough bool
		hasAfter   bool
		turns      int
		limit      int
		want       int
	}{
		{"through wins", true, true, 5, 20, 1000},
		{"after wins over turns", false, true, 5, 20, 500},
		{"turns cap", false, false, 3, 20, 2000},
		{"explicit valid limit", false, false, 0, 120, 120},
		{"default when zero", false, false, 0, 0, 80},
		{"default when oversized", false, false, 0, 999, 80},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LogicalPageLimit(tc.hasThrough, tc.hasAfter, tc.turns, tc.limit); got != tc.want {
				t.Fatalf("LogicalPageLimit = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestPageWindow(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	t.Run("newest full tail", func(t *testing.T) {
		from, through, newest, ok := PageWindow(10, nil, nil, nil, nil)
		if !ok || !newest || from != 0 || through != 10 {
			t.Fatalf("got (%d,%d,%v,%v), want (0,10,true,true)", from, through, newest, ok)
		}
	})
	t.Run("before clamps through", func(t *testing.T) {
		from, through, newest, ok := PageWindow(10, nil, nil, nil, intPtr(6))
		if !ok || !newest || from != 0 || through != 5 {
			t.Fatalf("got (%d,%d,%v,%v), want (0,5,true,true)", from, through, newest, ok)
		}
	})
	t.Run("after forward window", func(t *testing.T) {
		from, through, newest, ok := PageWindow(10, intPtr(4), nil, nil, nil)
		if !ok || newest || from != 4 || through != 10 {
			t.Fatalf("got (%d,%d,%v,%v), want (4,10,false,true)", from, through, newest, ok)
		}
	})
	t.Run("through overrides after and before clamps", func(t *testing.T) {
		from, through, newest, ok := PageWindow(20, intPtr(1), intPtr(3), intPtr(12), intPtr(9))
		if !ok || newest || from != 2 || through != 8 {
			t.Fatalf("got (%d,%d,%v,%v), want (2,8,false,true)", from, through, newest, ok)
		}
	})
	t.Run("empty inverted range returns ok=false", func(t *testing.T) {
		if _, _, _, ok := PageWindow(10, intPtr(12), nil, nil, nil); ok {
			t.Fatal("expected ok=false when through < from")
		}
	})
}

func TestNormalizeBackwardToSeq(t *testing.T) {
	if got := NormalizeBackwardToSeq(5, 10, true, true); got != 9 {
		t.Fatalf("got %d, want 9", got)
	}
	if got := NormalizeBackwardToSeq(5, 10, false, true); got != 5 {
		t.Fatalf("explicit to_seq must not be overwritten: got %d", got)
	}
	if got := NormalizeBackwardToSeq(5, 10, true, false); got != 5 {
		t.Fatalf("non-inner active segment must keep to_seq: got %d", got)
	}
	if got := NormalizeBackwardToSeq(9, 10, true, true); got != 9 {
		t.Fatalf("already adjacent to_seq changed: got %d", got)
	}
}

func TestBackwardPageStep(t *testing.T) {
	t.Run("turns read continues backward within segment when supervision items yield zero prompts", func(t *testing.T) {
		next, cont, moreOlder, stop := BackwardPageStep(4, 2000, 2, func() int { return 0 }, 0, 11, 7, true, 6, true)
		if !cont || next != 7 || moreOlder || stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 7 true false false", next, cont, moreOlder, stop)
		}
	})

	t.Run("turns read stops once prompt budget reached and preserves moreOlder from older segments", func(t *testing.T) {
		next, cont, moreOlder, stop := BackwardPageStep(8, 2000, 2, func() int { return 2 }, 1, 7, 1, false, 0, true)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
	})

	t.Run("exhausted segment advances to older segment without stopping", func(t *testing.T) {
		next, cont, moreOlder, stop := BackwardPageStep(2, 2000, 2, func() int { return 1 }, 0, 0, 1, false, 0, true)
		if cont || next != 0 || moreOlder || stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 0 false false false", next, cont, moreOlder, stop)
		}
	})

	t.Run("limit read never skips unread segment items into older segment", func(t *testing.T) {
		next, cont, moreOlder, stop := BackwardPageStep(2, 80, 0, nil, 0, 11, 9, true, 8, true)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
	})

	t.Run("turns read stops with has_more at MaxSegmentBackwardPages cap", func(t *testing.T) {
		next, cont, moreOlder, stop := BackwardPageStep(16, 2000, 2, func() int { return 0 }, MaxSegmentBackwardPages-1, 20, 15, true, 14, true)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
	})

	t.Run("non-decreasing firstItemSeq prevents infinite inner loop", func(t *testing.T) {
		next, cont, moreOlder, stop := BackwardPageStep(4, 2000, 2, func() int { return 0 }, 1, 7, 7, true, 6, false)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
	})

	t.Run("hitting item limit stops and reports moreOlder when segment or older segments remain", func(t *testing.T) {
		next, cont, moreOlder, stop := BackwardPageStep(80, 80, 0, nil, 0, 0, 1, false, 0, true)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
		_, cont, moreOlder, stop = BackwardPageStep(80, 80, 0, nil, 0, 0, 1, false, 0, false)
		if cont || moreOlder || !stop {
			t.Fatalf("got cont=%v moreOlder=%v stop=%v, want false false true", cont, moreOlder, stop)
		}
	})
}

func TestBackwardPagerAutomatedShortCircuitAndHumanPaging(t *testing.T) {
	t.Run("modern runtime-sdk automated fallback stops on first page when want >= 2", func(t *testing.T) {
		var pager BackwardPager
		page1 := []proto.Item{
			{ID: "auto1", Seq: 90, Role: "user", Kind: proto.KindText, Text: "<scheduled-task>check build</scheduled-task>"},
			{ID: "r1", Seq: 91, Role: "assistant", Kind: proto.KindText, Text: "all green"},
		}
		next, cont, moreOlder, stop := pager.Step(page1, page1, 2000, 5, 0, 0, page1, true, 89, true)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
	})

	t.Run("supervision-only fallback with Injected stops on first page when want >= 2", func(t *testing.T) {
		var pager BackwardPager
		page1 := []proto.Item{
			{ID: "sup1", Seq: 50, Role: "user", Kind: proto.KindText, Text: "supervise", Injected: &proto.Injected{Kind: proto.InjectedSystem, State: "supervise"}},
			{ID: "r1", Seq: 51, Role: "assistant", Kind: proto.KindText, Text: "ok"},
		}
		next, cont, moreOlder, stop := pager.Step(page1, page1, 2000, 5, 0, 0, page1, true, 49, false)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
	})

	t.Run("older runtime returning want automated turns retries once then stops at MaxZeroPromptAutoPages", func(t *testing.T) {
		var pager BackwardPager
		page1 := []proto.Item{
			{ID: "sup1", Seq: 20, Role: "user", Kind: proto.KindText, Wake: true, Text: "wake 1"},
			{ID: "sup2", Seq: 22, Role: "user", Kind: proto.KindText, Wake: true, Text: "wake 2"},
		}
		next, cont, moreOlder, stop := pager.Step(page1, page1, 2000, 2, 0, 0, page1, true, 19, false)
		if !cont || next != 20 || moreOlder || stop {
			t.Fatalf("first auto page: got next=%d cont=%v moreOlder=%v stop=%v, want 20 true false false", next, cont, moreOlder, stop)
		}
		page2 := []proto.Item{
			{ID: "sup3", Seq: 10, Role: "user", Kind: proto.KindText, Wake: true, Text: "wake 3"},
			{ID: "sup4", Seq: 12, Role: "user", Kind: proto.KindText, Wake: true, Text: "wake 4"},
		}
		all := append(append([]proto.Item(nil), page1...), page2...)
		next, cont, moreOlder, stop = pager.Step(all, page2, 2000, 2, 1, 20, page2, true, 9, false)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("second auto page: got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
	})

	t.Run("single huge human turn with zero user boundaries keeps paging past MaxZeroPromptAutoPages", func(t *testing.T) {
		var pager BackwardPager
		var all []proto.Item
		for inner := 0; inner < MaxZeroPromptAutoPages+1; inner++ {
			base := 100 - inner*10
			chunk := []proto.Item{
				{ID: "tool", Seq: base, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash"},
				{ID: "res", Seq: base + 1, Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1", Text: "ok"},
			}
			all = append(all, chunk...)
			reqBefore := 0
			if inner > 0 {
				reqBefore = base + 10
			}
			next, cont, moreOlder, stop := pager.Step(all, chunk, 2000, 2, inner, reqBefore, chunk, true, base-1, false)
			if !cont || next != base || moreOlder || stop {
				t.Fatalf("inner=%d tool-only chunk stopped early: next=%d cont=%v moreOlder=%v stop=%v", inner, next, cont, moreOlder, stop)
			}
		}
	})

	t.Run("agypane page with Queued or Task user turn does not short-circuit on page 0", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			extra proto.Item
		}{
			{"queued", proto.Item{ID: "q1", Seq: 92, Role: "user", Kind: proto.KindText, Queued: true, Text: "queued followup"}},
			{"task", proto.Item{ID: "t1", Seq: 92, Role: "user", Kind: proto.KindText, Task: &proto.TaskNote{TaskID: "bg-1"}, Text: "task done"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var pager BackwardPager
				page1 := []proto.Item{
					{ID: "auto1", Seq: 90, Role: "user", Kind: proto.KindText, Text: "<scheduled-task>tick</scheduled-task>"},
					{ID: "r1", Seq: 91, Role: "assistant", Kind: proto.KindText, Text: "ok"},
					tc.extra,
				}
				next, cont, moreOlder, stop := pager.Step(page1, page1, 2000, 5, 0, 0, page1, true, 89, false)
				if !cont || next != 90 || moreOlder || stop {
					t.Fatalf("page 0 (%s): got next=%d cont=%v moreOlder=%v stop=%v, want 90 true false false", tc.name, next, cont, moreOlder, stop)
				}
				page2 := []proto.Item{
					{ID: "auto0", Seq: 80, Role: "user", Kind: proto.KindText, Text: "<scheduled-task>prev</scheduled-task>"},
				}
				all := append(append([]proto.Item(nil), page1...), page2...)
				next, cont, moreOlder, stop = pager.Step(all, page2, 2000, 5, 1, 90, page2, true, 79, false)
				if cont || next != 0 || !moreOlder || !stop {
					t.Fatalf("page 1 (%s): got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", tc.name, next, cont, moreOlder, stop)
				}
			})
		}
	})

	t.Run("orcabridge 200-item automated page does not short-circuit on page 0", func(t *testing.T) {
		var pager BackwardPager
		page1 := make([]proto.Item, 0, 200)
		page1 = append(page1, proto.Item{ID: "auto1", Seq: 300, Role: "user", Kind: proto.KindText, Text: "<scheduled-task>tick</scheduled-task>"})
		for i := 1; i < 200; i++ {
			page1 = append(page1, proto.Item{ID: "tool", Seq: 300 + i, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash"})
		}
		next, cont, moreOlder, stop := pager.Step(page1, page1, 2000, 5, 0, 0, page1, true, 299, false)
		if !cont || next != 300 || moreOlder || stop {
			t.Fatalf("200-item page 0: got next=%d cont=%v moreOlder=%v stop=%v, want 300 true false false", next, cont, moreOlder, stop)
		}
		page2 := []proto.Item{
			{ID: "auto0", Seq: 100, Role: "user", Kind: proto.KindText, Text: "<scheduled-task>prev</scheduled-task>"},
		}
		all := append(append([]proto.Item(nil), page1...), page2...)
		next, cont, moreOlder, stop = pager.Step(all, page2, 2000, 5, 1, 300, page2, true, 99, false)
		if cont || next != 0 || !moreOlder || !stop {
			t.Fatalf("page 1 cap: got next=%d cont=%v moreOlder=%v stop=%v, want 0 false true true", next, cont, moreOlder, stop)
		}
	})

	t.Run("pure image-only user message counts as human prompt and resets zero-prompt streak", func(t *testing.T) {
		var pager BackwardPager
		page1 := []proto.Item{
			{ID: "img1", Seq: 50, Role: "user", Kind: proto.KindImage},
			{ID: "auto1", Seq: 51, Role: "user", Kind: proto.KindText, Text: "<scheduled-task>tick</scheduled-task>"},
		}
		next, cont, moreOlder, stop := pager.Step(page1, page1, 2000, 5, 0, 0, page1, true, 49, false)
		if !cont || next != 50 || moreOlder || stop {
			t.Fatalf("image human turn must keep paging: got next=%d cont=%v moreOlder=%v stop=%v", next, cont, moreOlder, stop)
		}
	})

	t.Run("user-initiated scheduled-task, image, LEAD_RES_RE, supervise, and strict user_initiated regex", func(t *testing.T) {
		items := []proto.Item{
			{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: `<scheduled-task user_initiated="true">run now</scheduled-task>`},
			{ID: "u2", Seq: 2, Role: "user", Kind: proto.KindText, ClientMsgID: "c1", Text: "<scheduled-task>quoted</scheduled-task>"},
			{ID: "u3", Seq: 3, Role: "user", Kind: proto.KindImage},
			{ID: "u4", Seq: 4, Role: "user", Kind: proto.KindText, Text: `<scheduled-task user_initiated=true>unquoted</scheduled-task>`},
			{ID: "a1", Seq: 5, Role: "user", Kind: proto.KindText, Source: &proto.MessageSource{Kind: proto.SourceScheduledTask}, Text: "cron tick"},
			{ID: "a2", Seq: 6, Role: "user", Kind: proto.KindText, Source: &proto.MessageSource{Kind: "SUPERVISE"}, Text: "check agent"},
			{ID: "a3", Seq: 7, Role: "user", Kind: proto.KindText, Text: "<persona-context kind=\"supervise\">meta</persona-context>\ncheck now"},
			{ID: "a4", Seq: 8, Role: "user", Kind: proto.KindText, Text: "Content of persona-context://tasks/1:\n<persona-view-errors>none</persona-view-errors>\n<scheduled-task>tick</scheduled-task>"},
			{ID: "a5", Seq: 9, Role: "user", Kind: proto.KindText, Text: `<scheduled-task user_initiated="false" enabled="true">tick</scheduled-task>`},
		}
		prompts, human, auto, raw := CountBackwardPageTurns(items)
		if prompts != 9 || human != 4 || auto != 5 || raw != 9 {
			t.Fatalf("CountBackwardPageTurns = (%d,%d,%d,%d), want (9,4,5,9)", prompts, human, auto, raw)
		}
	})
}

func TestOpenBackoffScheduleAndReset(t *testing.T) {
	var b OpenBackoff[string]
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

	if !b.Allow("k", "sig1", t0) {
		t.Fatal("initial allow must be true")
	}
	// First unsettled scan permits one immediate retry.
	if backedOff := b.Note("k", "sig1", t0); backedOff {
		t.Fatal("first note must allow immediate retry")
	}
	if !b.Allow("k", "sig1", t0) {
		t.Fatal("immediate retry must be allowed")
	}
	// Second unsettled scan with identical signature enters 30s backoff.
	if backedOff := b.Note("k", "sig1", t0); !backedOff {
		t.Fatal("second note must arm backoff")
	}
	if b.Allow("k", "sig1", t0.Add(29*time.Second)) {
		t.Fatal("must stay blocked inside 30s backoff")
	}
	if !b.Allow("k", "sig1", t0.Add(OpenScanBaseBackoff)) {
		t.Fatal("must allow recheck once 30s elapsed")
	}
	// Third unsettled scan doubles to 60s.
	b.Note("k", "sig1", t0.Add(OpenScanBaseBackoff))
	if b.Allow("k", "sig1", t0.Add(OpenScanBaseBackoff+59*time.Second)) {
		t.Fatal("must stay blocked inside 60s backoff")
	}
	// A changed signature bypasses backoff immediately.
	if !b.Allow("k", "sig2", t0.Add(OpenScanBaseBackoff+time.Second)) {
		t.Fatal("changed signature must bypass backoff")
	}
	// Clear resets backoff for the original signature too.
	b.Clear("k")
	if !b.Allow("k", "sig1", t0.Add(OpenScanBaseBackoff+time.Second)) {
		t.Fatal("cleared key must allow immediately")
	}
}

func TestPersistWithRetry(t *testing.T) {
	errChanged := errors.New("changed")
	errUnavail := errors.New("unavailable")
	errDB := errors.New("db down")
	isChanged := func(err error) bool { return errors.Is(err, errChanged) }
	isUnavail := func(err error) bool { return errors.Is(err, errUnavail) }

	t.Run("same generation newer tail is a no-op", func(t *testing.T) {
		calls := 0
		rotated := 0
		err := PersistWithRetry("prev", "h1", true, 100,
			func(string, int64) error {
				calls++
				return errChanged
			},
			func() (string, string, int64, bool) { return "latest", "h1", 200, true },
			isChanged, isUnavail,
			func() { rotated++ },
		)
		if err != nil || calls != 1 || rotated != 0 {
			t.Fatalf("got err=%v calls=%d rotated=%d, want nil 1 0", err, calls, rotated)
		}
	})

	t.Run("same generation non-tail retries once with max revision", func(t *testing.T) {
		var revs []int64
		var prevs []string
		err := PersistWithRetry("prev", "h1", false, 100,
			func(prev string, rev int64) error {
				prevs = append(prevs, prev)
				revs = append(revs, rev)
				if len(revs) == 1 {
					return errChanged
				}
				return nil
			},
			func() (string, string, int64, bool) { return "latest", "h1", 200, true },
			isChanged, isUnavail, nil,
		)
		if err != nil || len(revs) != 2 || revs[1] != 200 || prevs[1] != "latest" {
			t.Fatalf("got err=%v prevs=%v revs=%v, want nil [prev latest] [100 200]", err, prevs, revs)
		}
	})

	t.Run("same generation retry surfacing real error returns it", func(t *testing.T) {
		calls := 0
		err := PersistWithRetry("prev", "h1", false, 100,
			func(string, int64) error {
				calls++
				if calls == 1 {
					return errChanged
				}
				return errDB
			},
			func() (string, string, int64, bool) { return "latest", "h1", 200, true },
			isChanged, isUnavail, nil,
		)
		if !errors.Is(err, errDB) || calls != 2 {
			t.Fatalf("got err=%v calls=%d, want errDB 2", err, calls)
		}
	})

	t.Run("different generation marks dirty and wakes sync without error", func(t *testing.T) {
		calls := 0
		rotated := 0
		err := PersistWithRetry("prev", "h2", true, 150,
			func(string, int64) error {
				calls++
				return errChanged
			},
			func() (string, string, int64, bool) { return "latest", "h1", 100, true },
			isChanged, isUnavail,
			func() { rotated++ },
		)
		if err != nil || calls != 1 || rotated != 1 {
			t.Fatalf("got err=%v calls=%d rotated=%d, want nil 1 1", err, calls, rotated)
		}
	})

	t.Run("unavailable generation passes through without reloading", func(t *testing.T) {
		reloads := 0
		err := PersistWithRetry("prev", "", true, 100,
			func(string, int64) error { return errUnavail },
			func() (string, string, int64, bool) { reloads++; return "", "", 0, false },
			isChanged, isUnavail, nil,
		)
		if !errors.Is(err, errUnavail) || reloads != 0 {
			t.Fatalf("got err=%v reloads=%d, want errUnavail 0", err, reloads)
		}
	})
}

func TestTailCommittedCoversBothDirectionsOfTheLiveTail(t *testing.T) {
	five, zero, negative := 5, 0, -1
	type read struct {
		forward, bounded, last, frozen bool
		inner                          int
	}
	tail, forwardTail := read{last: true}, read{forward: true, last: true}
	cases := []struct {
		name      string
		read      read
		committed *int
		want      int // -1: nil
	}{
		{"newest backward page", tail, &five, 11},
		{"forward catch-up reaching the tail", forwardTail, &five, 11},
		{"forward catch-up ignores the backward page index", read{forward: true, last: true, inner: 3}, &five, 11},
		{"zero watermark is a real one", forwardTail, &zero, 6},
		{"older backward page of the tail", read{last: true, inner: 1}, &five, -1},
		{"backward page capped by before_seq", read{last: true, bounded: true}, &five, -1},
		{"forward through_seq range", read{forward: true, last: true, bounded: true}, &five, -1},
		{"forward read of an older segment", read{forward: true}, &five, -1},
		{"backward read of an older segment", read{}, &five, -1},
		{"frozen newest segment", read{forward: true, last: true, frozen: true}, &five, -1},
		{"source without a watermark", forwardTail, nil, -1},
		{"negative watermark", forwardTail, &negative, -1},
	}
	for _, c := range cases {
		r := c.read
		got := TailCommitted(r.forward, r.bounded, r.last, r.frozen, r.inner, 6, c.committed)
		if c.want < 0 {
			if got != nil {
				t.Errorf("%s: committed = %d, want nil", c.name, *got)
			}
			continue
		}
		if got == nil || *got != c.want {
			t.Errorf("%s: committed = %v, want %d", c.name, got, c.want)
		}
	}
}
