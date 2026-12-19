package kbhistory

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// runTwoClassAnchor reads msgs backwards in fixed-size pages (each page oldest first), resuming the filter from its
// JSON state after every page when resume is set, and returns the emitted non-omission positions plus the near-class
// membership the filter reported.
func runTwoClassAnchor(t *testing.T, msgs []history.SourceMessage, mineSpan, mentionSpan, chunk int, resume bool) (kept []int, nearMine, nearMention map[int]bool) {
	t.Helper()
	nearMine = map[int]bool{}
	nearMention = map[int]bool{}
	f := newAnchorFilter(mine, mineSpan, nil)
	f.MentionAnchor = func(m history.SourceMessage) bool { return m.Mentioned }
	f.MentionSpan = mentionSpan
	f.NearMine = func(m history.SourceMessage) {
		var p int
		fmt.Sscan(m.Position, &p)
		nearMine[p] = true
	}
	f.NearMention = func(m history.SourceMessage) {
		var p int
		fmt.Sscan(m.Position, &p)
		nearMention[p] = true
	}
	var out []history.SourceMessage
	for end := len(msgs); end > 0; {
		start := max(0, end-chunk)
		out = append(out, f.Push(msgs[start:end])...)
		end = start
		if resume {
			raw, err := json.Marshal(f.State())
			if err != nil {
				t.Fatal(err)
			}
			var st history.AnchorFilterState
			if err := json.Unmarshal(raw, &st); err != nil {
				t.Fatal(err)
			}
			f = newAnchorFilter(mine, mineSpan, &st)
			f.MentionAnchor = func(m history.SourceMessage) bool { return m.Mentioned }
			f.MentionSpan = mentionSpan
			f.NearMine = func(m history.SourceMessage) {
				var p int
				fmt.Sscan(m.Position, &p)
				nearMine[p] = true
			}
			f.NearMention = func(m history.SourceMessage) {
				var p int
				fmt.Sscan(m.Position, &p)
				nearMention[p] = true
			}
		}
	}
	out = append(out, f.Flush()...)
	for _, m := range out {
		if m.Type == history.TypeOmitted {
			continue
		}
		var p int
		fmt.Sscan(m.Position, &p)
		kept = append(kept, p)
	}
	slices.Sort(kept)
	return kept, nearMine, nearMention
}

// expectedTwoClassWindows is the union of ±span windows around mine and mention anchors.
func expectedTwoClassWindows(msgs []history.SourceMessage, mineSpan, mentionSpan int) []int {
	keep := map[int]bool{}
	for i, m := range msgs {
		switch {
		case m.Mine:
			for j := max(0, i-mineSpan); j <= min(len(msgs)-1, i+mineSpan); j++ {
				keep[j] = true
			}
		case m.Mentioned:
			for j := max(0, i-mentionSpan); j <= min(len(msgs)-1, i+mentionSpan); j++ {
				keep[j] = true
			}
		}
	}
	var out []int
	for p := range keep {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func TestAnchorFilterTwoClassesOwnSpans(t *testing.T) {
	const n = 400
	msgs := conversation(n, 60, 300) // owner anchors
	for _, p := range []int{120, 250} {
		msgs[p].Mentioned = true // mention-only anchors with their own windows
	}
	// The two classes' anchors are disjoint here so the expected windows are the exact union.
	want := expectedTwoClassWindows(msgs, 5, 7)
	for _, resume := range []bool{false, true} {
		got, nearMine, nearMention := runTwoClassAnchor(t, msgs, 5, 7, 13, resume)
		if !slices.Equal(got, want) {
			t.Fatalf("resume=%v kept %v, want %v", resume, got, want)
		}
		// Every kept position inside a mine window is reported near-mine; every one inside a mention window near-mention.
		for _, p := range got {
			inMine := false
			for _, a := range []int{60, 300} {
				if p >= a-5 && p <= a+5 {
					inMine = true
				}
			}
			inMention := false
			for _, a := range []int{120, 250} {
				if p >= a-7 && p <= a+7 {
					inMention = true
				}
			}
			if inMine && !nearMine[p] {
				t.Fatalf("resume=%v position %d in a mine window but not reported NearMine", resume, p)
			}
			if inMention && !nearMention[p] {
				t.Fatalf("resume=%v position %d in a mention window but not reported NearMention", resume, p)
			}
			if !inMine && nearMine[p] {
				t.Fatalf("resume=%v position %d reported NearMine outside every mine window", resume, p)
			}
			if !inMention && nearMention[p] {
				t.Fatalf("resume=%v position %d reported NearMention outside every mention window", resume, p)
			}
		}
		// The mention-only anchors themselves are reported to the mention class.
		for _, p := range []int{120, 250} {
			if !nearMention[p] {
				t.Fatalf("resume=%v mention anchor %d not reported NearMention", resume, p)
			}
		}
	}
}

// A message matching both anchor predicates opens both classes: it is emitted once and reported to both near
// callbacks (the two counters are independent).
func TestAnchorFilterDualAnchorTriggersBothClasses(t *testing.T) {
	f := newAnchorFilter(mine, 5, nil)
	f.MentionAnchor = func(m history.SourceMessage) bool { return m.Mentioned }
	f.MentionSpan = 2
	var mineN, mentionN int
	f.NearMine = func(history.SourceMessage) { mineN++ }
	f.NearMention = func(history.SourceMessage) { mentionN++ }
	m := history.SourceMessage{ID: "7", Position: "7", Mine: true, Mentioned: true}
	out := f.Push([]history.SourceMessage{m})
	if len(out) != 1 || out[0].Position != "7" {
		t.Fatalf("dual anchor emitted %d messages: %+v", len(out), out)
	}
	if mineN != 1 || mentionN != 1 {
		t.Fatalf("dual anchor near callbacks mine=%d mention=%d, want 1/1", mineN, mentionN)
	}
}

// Overlapping windows of the two classes must not truncate each other's older-side context. With mineSpan=10 and
// mentionSpan=2, a mention anchor two positions older than a mine anchor leaves all ten mine older-side messages
// kept, and the mention's two older-side messages (inside the mine remaining range) are tagged NearMine and
// NearMention. The old single-counter design reset the mine count when the mention anchor hit and dropped the
// six oldest mine-context messages.
func TestAnchorFilterOverlappingWindowsDoNotTruncate(t *testing.T) {
	const minePos, mentionPos = 100, 98
	msgs := conversation(120, minePos) // msgs[100].Mine = true
	msgs[mentionPos].Mentioned = true  // msgs[98] is a mention-only anchor, 2 positions older

	var nearMine, nearMention = map[int]bool{}, map[int]bool{}
	f := newAnchorFilter(mine, 10, nil)
	f.MentionAnchor = func(m history.SourceMessage) bool { return m.Mentioned }
	f.MentionSpan = 2
	f.NearMine = func(m history.SourceMessage) { nearMine[mustPos(m)] = true }
	f.NearMention = func(m history.SourceMessage) { nearMention[mustPos(m)] = true }

	var kept []int
	for _, m := range f.Push(msgs) { // one page: the filter scans the oldest-first slice newest to oldest
		if m.Type != history.TypeOmitted {
			kept = append(kept, mustPos(m))
		}
	}
	for _, m := range f.Flush() {
		if m.Type != history.TypeOmitted {
			kept = append(kept, mustPos(m))
		}
	}
	slices.Sort(kept)
	keptSet := map[int]bool{}
	for _, p := range kept {
		keptSet[p] = true
	}
	// All ten mine older-side context positions (minePos-10 .. minePos-1) plus the mine anchor are kept and every
	// one of them is NearMine-tagged: the geometric mineSpan=10 window is exactly [minePos-10, minePos]. The
	// interleaved mention anchor at mentionPos (98) is inside it and must carry NearMine via the anchor-branch
	// consumption step.
	for p := minePos - 10; p <= minePos; p++ {
		if !keptSet[p] {
			t.Fatalf("mine window position %d was truncated/lost; kept=%v", p, kept)
		}
		if !nearMine[p] {
			t.Fatalf("mine window position %d must be NearMine-tagged; nearMine=%v", p, nearMine)
		}
	}
	// The far edge must not spill one position past the span: minePos-11 (89) is neither tagged nor kept.
	if nearMine[minePos-11] {
		t.Fatalf("position %d leaks one past the mine span (NearMine)", minePos-11)
	}
	if keptSet[minePos-11] {
		t.Fatalf("position %d must not be kept outside the mine window; kept=%v", minePos-11, kept)
	}
	// The mention anchor and its two older-side messages are kept and NearMention-tagged.
	for p := mentionPos - 2; p <= mentionPos; p++ {
		if !keptSet[p] || !nearMention[p] {
			t.Fatalf("mention window position %d kept=%v nearMention=%v", p, keptSet[p], nearMention[p])
		}
	}
	// The overlap (the mention's older context at 97 and 96, inside the mine range) is reported to both classes.
	for _, p := range []int{mentionPos - 1, mentionPos - 2} {
		if !nearMine[p] || !nearMention[p] {
			t.Fatalf("overlap position %d nearMine=%v nearMention=%v (want both)", p, nearMine[p], nearMention[p])
		}
	}
	// The mine-only tail of its older window is still reported NearMine after the mention window drained.
	for _, p := range []int{minePos - 10, minePos - 9} {
		if !nearMine[p] {
			t.Fatalf("mine tail position %d not reported NearMine: %v", p, nearMine)
		}
	}
}

// When the two spans differ and windows do not overlap, the smaller class's window is not widened by the ring cap:
// a mention anchor with span 1 keeps only its own three positions even though the mine class buffers 5.
func TestAnchorFilterMentionSpanIsNotWidenedByMineRing(t *testing.T) {
	const n = 200
	msgs := conversation(n, 100) // one mine anchor, span 5
	msgs[40].Mentioned = true    // isolated mention anchor, span 1: window [39,41]
	want := expectedTwoClassWindows(msgs, 5, 1)
	got, _, nearMention := runTwoClassAnchor(t, msgs, 5, 1, 7, false)
	if !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	for _, p := range []int{39, 40, 41} {
		if !nearMention[p] {
			t.Fatalf("mention window edge %d not near-mention: %v", p, nearMention)
		}
	}
	for _, p := range []int{38, 42} {
		if nearMention[p] {
			t.Fatalf("position %d outside the mention span was marked near-mention", p)
		}
	}
}

// A persisted filter state from the old single-class shape (no older_mention field) restores as the mine class, so
// an Older window crossing a restart keeps reporting NearMine.
func TestAnchorFilterStateDefaultsToMineClass(t *testing.T) {
	st := history.AnchorFilterState{Older: 2}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var restored history.AnchorFilterState
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.OlderMention != 0 {
		t.Fatal("missing older_mention must restore as zero (no mention window)")
	}
	f := newAnchorFilter(mine, 5, &restored)
	var got []int
	f.NearMine = func(m history.SourceMessage) { got = append(got, mustPos(m)) }
	f.NearMention = func(m history.SourceMessage) { t.Fatalf("NearMention called from a legacy mine window: %+v", m) }
	// A page is oldest first; the filter scans it newest to oldest. The persisted Older=2 window belongs to the mine
	// class, so both messages are reported NearMine in scan order (newest first).
	base := time.Date(2025, 3, 1, 8, 0, 0, 0, time.UTC)
	out := f.Push([]history.SourceMessage{
		{ID: "9", Position: "9", At: base.Add(9 * time.Minute)},
		{ID: "10", Position: "10", At: base.Add(10 * time.Minute)},
	})
	if len(out) != 2 {
		t.Fatalf("expected the two Older messages emitted, got %d", len(out))
	}
	if !slices.Equal(got, []int{10, 9}) {
		t.Fatalf("near-mine reports %v, want [10 9]", got)
	}
}

func mustPos(m history.SourceMessage) int {
	var p int
	fmt.Sscan(m.Position, &p)
	return p
}
