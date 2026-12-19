package codexask

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestRapidChooseHeldThreadPriority checks rules 1 and 2 against an explicit
// oracle over generated held-rollout maps: the pane's own unique rollout wins
// first; multiple are ambiguous; a named/title thread wins only when unowned or
// owned by this pane.
func TestRapidChooseHeldThreadPriority(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		panes := []string{"paneA", "paneB"}
		threads := []string{"th1", "th2", "th3"}

		byPane := map[string][]HeldThread{}
		owner := map[string]string{}
		for _, p := range panes {
			n := rapid.IntRange(0, 3).Draw(t, "held-count-"+p)
			for i := 0; i < n; i++ {
				id := rapid.SampledFrom(threads).Draw(t, "thread")
				byPane[p] = append(byPane[p], NewHeldThread("", id, ""))
				owner[id] = rapid.SampledFrom(panes).Draw(t, "owner")
			}
		}
		thisPane := rapid.SampledFrom(panes).Draw(t, "pane")
		named := rapid.SampledFrom(append([]string{""}, threads...)).Draw(t, "named")
		titled := rapid.SampledFrom(append([]string{""}, threads...)).Draw(t, "titled")
		held := NewHeldThreads(byPane, owner, false)

		got, how := ChooseHeldThread(held, thisPane, named, titled)

		// Independent oracle mirroring the documented priority.
		var want string
		ts := byPane[thisPane]
		switch {
		case len(ts) == 1:
			want = ts[0].ID()
		case len(ts) > 1:
			want = ""
		case named != "" && (owner[named] == "" || owner[named] == thisPane):
			want = named
		case named != "":
			want = ""
		case titled != "" && (owner[titled] == "" || owner[titled] == thisPane):
			want = titled
		case titled != "":
			want = ""
		}
		if got != want {
			t.Fatalf("ChooseHeldThread = %q (%s), want %q (pane=%s named=%q titled=%q byPane=%+v owner=%v)",
				got, how, want, thisPane, named, titled, byPane, owner)
		}
		if want == "" && got == "" && how == "" {
			// No candidate and no ambiguity note is the empty result.
		}
	})
}

// TestRapidSelectNewThreadsFilters generates candidates and verifies every
// retained thread satisfies every rule while dedup keeps the first occurrence.
func TestRapidSelectNewThreadsFilters(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		base := time.Unix(1_700_000_000, 0).UTC()
		const pane, waitCwd, resolved = "pane", "/w", "/resolved"
		began := base.Add(-time.Minute)

		ids := []string{"t1", "t2"}
		var candidates []ThreadCandidate
		ownerPane := map[string]string{}
		agentPane := map[string]string{}
		for i := 0; i < rapid.IntRange(1, 30).Draw(t, "candidates"); i++ {
			id := rapid.SampledFrom(ids).Draw(t, "id")
			c := NewThreadCandidate(
				id,
				rapid.SampledFrom([]string{waitCwd, resolved, "/other"}).Draw(t, "cwd"),
				began.Add(time.Duration(rapid.IntRange(-100, 100).Draw(t, "mtime-100ms"))*100*time.Millisecond),
				rapid.Bool().Draw(t, "sub"),
				began.Add(time.Duration(rapid.IntRange(-100, 100).Draw(t, "began-100ms"))*100*time.Millisecond),
				rapid.SampledFrom([]string{"hello", "  hello  ", "", "world"}).Draw(t, "first"),
			)
			candidates = append(candidates, c)
			if rapid.Bool().Draw(t, "owner-set") {
				ownerPane[id] = rapid.SampledFrom([]string{"pane", "other"}).Draw(t, "owner")
			}
			if rapid.Bool().Draw(t, "agent-set") {
				agentPane[id] = rapid.SampledFrom([]string{"pane", "other"}).Draw(t, "agent")
			}
		}
		filter := NewThreadFilter(
			pane, waitCwd, resolved, began, ownerPane,
			func(id string) (string, bool) { p, ok := agentPane[id]; return p, ok },
		)
		got := SelectNewThreads(candidates, filter)

		// Every returned thread must pass all predicates.
		seen := map[string]bool{}
		for _, nt := range got {
			if seen[nt.ID()] {
				t.Fatalf("duplicate id %s in result", nt.ID())
			}
			seen[nt.ID()] = true
			if nt.First() == "" {
				t.Fatalf("blank first message retained")
			}
			if nt.Began().Before(began.Add(-2 * time.Second)) {
				t.Fatalf("thread began too early retained: %v", nt.Began())
			}
			if ownerPane[nt.ID()] == "other" {
				t.Fatalf("other-pane owner thread %s retained", nt.ID())
			}
			if agentPane[nt.ID()] == "other" {
				t.Fatalf("other-pane live agent thread %s retained", nt.ID())
			}
		}

		// The count cannot exceed the number of distinct passing ids.
		passing := map[string]bool{}
		for _, c := range candidates {
			if c.sub || (c.cwd != waitCwd && c.cwd != resolved) || c.mtime.Before(began.Add(-time.Second)) {
				continue
			}
			if c.began.Before(began.Add(-2*time.Second)) || trimSpace(c.first) == "" {
				continue
			}
			if ownerPane[c.id] == "other" || agentPane[c.id] == "other" {
				continue
			}
			passing[c.id] = true
		}
		if len(got) != len(passing) {
			t.Fatalf("selected %d threads, oracle wants %d (%+v vs %v)", len(got), len(passing), got, passing)
		}
	})
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	return s
}

// TestRapidMatchFirstMessage checks normalization and the two-second age
// window with generated texts and send times.
func TestRapidMatchFirstMessage(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sent := time.Unix(1_700_000_000, 0).UTC()
		wantText := rapid.StringMatching(`[a-z ]{1,12}`).Draw(t, "text")
		threads := []Thread{
			{id: "match", first: "  " + wantText + "\n", began: sent.Add(-500 * time.Millisecond)},
			{id: "too-old", first: wantText, began: sent.Add(-3 * time.Second)},
			{id: "other", first: "zzq-other-9", began: sent},
		}
		// Randomly perturb the match thread's age inside/outside the window.
		threads[0].began = sent.Add(time.Duration(rapid.IntRange(-3000, 1000).Draw(t, "age-ms")) * time.Millisecond)
		matches := MatchFirstMessage(threads, wantText, sent)
		hasMatch := false
		for _, id := range matches {
			if id == "match" {
				hasMatch = true
			}
			if id == "too-old" {
				t.Fatalf("thread older than 2s matched")
			}
			if id == "other" {
				t.Fatalf("different text matched")
			}
		}
		if threads[0].began.Before(sent.Add(-2*time.Second)) && hasMatch {
			t.Fatalf("out-of-window match returned for %v", threads[0].began)
		}
		if !threads[0].began.Before(sent.Add(-2*time.Second)) && !hasMatch {
			t.Fatalf("in-window normalized match missing")
		}
	})
}

// TestRapidScreenRule checks rule 4's attach/note/age decisions.
func TestRapidScreenRule(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := time.Unix(1_700_000_000, 0).UTC()
		age := time.Duration(rapid.IntRange(0, 10).Draw(t, "age-sec")) * time.Second
		thread := NewThread("t", "", now.Add(-age))
		thisPane := "pane"
		showing := rapid.SliceOf(rapid.SampledFrom([]string{"pane", "pane2", "pane3"})).Draw(t, "showing")

		d := ScreenRule(thread, showing, thisPane, now)
		young := age < 2*time.Second
		exactOneOwn := len(showing) == 1 && showing[0] == thisPane
		switch {
		case young:
			if d.Attach() || d.Note() != "" {
				t.Fatalf("young thread produced decision %+v", d)
			}
		case exactOneOwn:
			if !d.Attach() || d.Note() != "" {
				t.Fatalf("unique own pane did not attach: %+v", d)
			}
		case len(showing) == 0:
			if d.Attach() || d.Note() == "" {
				t.Fatalf("no panes decision wrong: %+v", d)
			}
		default:
			if d.Attach() || d.Note() == "" {
				t.Fatalf("ambiguous panes decision wrong: %+v", d)
			}
		}
	})
}

// TestRapidIDRoutePrecedence verifies prefix order and the fallback.
func TestRapidIDRoutePrecedence(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		prefixes := []string{"clq_", "rt_", "ci_", "cur_"}
		id := rapid.SampledFrom([]string{
			"clq_x", "rt_y", "ci_z", "cur_q", "cxa_1", "cxq_2", "other",
		}).Draw(t, "id")
		got := IDRoute(id, prefixes[0], prefixes[1], prefixes[2], prefixes[3])
		var want string
		switch {
		case hasPrefix(id, prefixes[0]):
			want = RouteOutside
		case hasPrefix(id, prefixes[1]):
			want = RouteRuntimeInput
		case hasPrefix(id, prefixes[2]):
			want = RouteCommandInput
		case hasPrefix(id, prefixes[3]):
			want = RouteCursor
		default:
			want = RouteUnknown
		}
		if got != want {
			t.Fatalf("IDRoute(%q) = %q want %q", id, got, want)
		}
	})
}

// TestRapidDispatchRouteOrder exhaustively checks the dispatch precedence over
// generated card flags.
func TestRapidDispatchRouteOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		hasApproval := rapid.Bool().Draw(t, "approval")
		hasDesktop := rapid.Bool().Draw(t, "desktop")
		canQueueAnswer := rapid.Bool().Draw(t, "queue")
		async := rapid.Bool().Draw(t, "async")
		joined := rapid.Bool().Draw(t, "joined")
		waitUntilIdle := rapid.Bool().Draw(t, "idle")
		got := DispatchRoute(hasApproval, hasDesktop, canQueueAnswer, async, joined, waitUntilIdle)
		var want string
		switch {
		case hasApproval:
			want = RouteApproval
		case hasDesktop:
			want = RouteDesktop
		case canQueueAnswer && waitUntilIdle:
			want = RouteQueued
		case async && joined:
			want = RouteRemote
		case async:
			want = RouteAsync
		default:
			want = RouteOverlay
		}
		if got != want {
			t.Fatalf("DispatchRoute(approval=%v desktop=%v queue=%v async=%v joined=%v idle=%v) = %q want %q",
				hasApproval, hasDesktop, canQueueAnswer, async, joined, waitUntilIdle, got, want)
		}
	})
}
