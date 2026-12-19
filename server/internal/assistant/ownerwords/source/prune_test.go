package source

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// ownerFillerCalls are n unrelated tool calls from start on, one every five seconds, enough to make the read prune.
func ownerFillerCalls(seq, n int, start time.Time) []proto.Item {
	out := make([]proto.Item, 0, n)
	for i := range n {
		out = append(out, ownerToolUse(seq+i, start.Add(time.Duration(i)*5*time.Second), "Bash",
			map[string]any{"command": fmt.Sprintf("git log --oneline -n %d", i+1)}))
	}
	return out
}

// ownerPagedRead serves each machine's pages newest first; a page's next one is asked for by its first seq.
func ownerPagedRead(pages map[string][]ownerPage) ownerReader {
	return func(_ context.Context, machine, _ string, before int) (ownerPage, error) {
		list := pages[machine]
		for i, p := range list {
			if before == 0 || (len(p.Items) > 0 && p.Items[len(p.Items)-1].Seq < before) {
				p.HasMore = i < len(list)-1
				return p, nil
			}
		}
		return ownerPage{}, nil
	}
}

// ownerRowSource is the source of the row whose text starts with prefix, "" when there is none.
func ownerRowSource(sc *ownerScan, prefix string) string {
	for _, r := range ownerRowsOf(sc, nil, nil, time.UTC) {
		if strings.HasPrefix(r.Text, prefix) {
			return r.Source
		}
	}
	return ""
}

// A session whose page is scheduled in this round but not consumed yet is open even though its computer's page
// budget is spent: the calls another session's page brought in before it must not be pruned away from its lines.
func TestOwnerScheduledSessionKeepsEvidence(t *testing.T) {
	words := "Please rebase the payment branch onto main and rerun the checks."
	at := ownerT0.Add(20 * time.Minute)
	sender := append([]proto.Item{ownerToolUse(1, at.Add(-10*time.Minute), "Bash",
		map[string]any{"command": "herdr prompt p2 '" + words + "'"})}, ownerFillerCalls(2, 40, at.Add(-9*time.Minute))...)
	pages := map[string][]ownerPage{
		"s": {{Items: sender}},
		"r": {{Items: []proto.Item{ownerText(1, at, words)}}},
	}
	targets := []ownerTarget{{machine: "s", machineName: "S", session: "s"}, {machine: "r", machineName: "R", session: "r"}}
	sc := ownerScanBounded(context.Background(), targets, ownerT0, ownerT0.Add(time.Hour), ownerPagedRead(pages), nil, 1, 1,
		ownerLineWordsMax, ownerRetainBytes)
	if got := ownerRowSource(sc, "Please rebase"); got != ownerSourceAgent {
		t.Fatalf("the receiving session's line is %q: its sender's call was pruned while its page was still scheduled", got)
	}
}

// What the prune keeps: a call an earlier page brought in still proves a line a later page of another session holds,
// and one that proves a line later in the page being consumed, whichever session is read first.
func TestOwnerPruneKeepsWhatLaterLinesNeed(t *testing.T) {
	words := "Ship the onboarding copy once the translations have been reviewed."
	at := ownerT0.Add(40 * time.Minute)
	proving := ownerToolUse(1, at.Add(-time.Minute), "Bash", map[string]any{"command": "herdr prompt p1 '" + words + "'"})
	t.Run("line on a later page", func(t *testing.T) {
		pages := map[string][]ownerPage{
			"s": {{Items: append([]proto.Item{proving}, ownerFillerCalls(2, 40, at.Add(-50*time.Second))...)}},
			"r": {
				{Items: []proto.Item{ownerText(9, at.Add(10*time.Minute), "A newer line on the first page.")}},
				{Items: []proto.Item{ownerText(5, at, words)}},
			},
			// Read after r's first page, with calls of its own after r's frontier: the prune drops those, not proving.
			"t": {{Items: ownerFillerCalls(1, 40, at.Add(11*time.Minute))}},
		}
		targets := []ownerTarget{{machine: "s", session: "s"}, {machine: "r", session: "r"}, {machine: "t", session: "t"}}
		for _, readers := range []int{1, ownerReaders} {
			sc := ownerScanBounded(context.Background(), targets, ownerT0, ownerT0.Add(2*time.Hour), ownerPagedRead(pages), nil, 10,
				readers, ownerLineWordsMax, ownerRetainBytes)
			if got := ownerRowSource(sc, "Ship the onboarding"); got != ownerSourceAgent {
				t.Fatalf("readers %d: the later page's line is %q", readers, got)
			}
		}
	})
	t.Run("prune in the middle of the line's page", func(t *testing.T) {
		receiver := append(ownerFillerCalls(1, 40, at.Add(-5*time.Minute)), ownerText(50, at, words))
		pages := map[string][]ownerPage{"s": {{Items: []proto.Item{proving}}}, "r": {{Items: receiver}}}
		for _, order := range [][]ownerTarget{
			{{machine: "s", session: "s"}, {machine: "r", session: "r"}},
			{{machine: "r", session: "r"}, {machine: "s", session: "s"}},
		} {
			for _, readers := range []int{1, ownerReaders} {
				sc := ownerScanBounded(context.Background(), order, ownerT0, ownerT0.Add(2*time.Hour), ownerPagedRead(pages), nil, 1,
					readers, ownerLineWordsMax, ownerRetainBytes)
				if got := ownerRowSource(sc, "Ship the onboarding"); got != ownerSourceAgent {
					t.Fatalf("%s first, readers %d: the line is %q", order[0].machine, readers, got)
				}
			}
		}
	})
}

// The prune predicate on its own: a call stays while another open session may still yield a line at or after it
// (its frontier plus ownerFrontierSlack), a session's own call or one later than every open frontier goes, a Persona
// conversation keeps nothing, and dropped calls leave nothing behind in the slice's spare capacity.
func TestOwnerPruneDropsUnneededCallsAndClearsThem(t *testing.T) {
	at := ownerT0
	call := func(session string, d time.Duration) ownerCall {
		return ownerCall{at: at.Add(d), machine: session, session: session, name: "Bash", who: session, words: strings.Repeat("w", 64)}
	}
	open := ownerReadState{target: ownerTarget{machine: "b", session: "b"}, oldestTS: at}
	with := func(f func(*ownerReadState)) ownerReadState {
		s := open
		f(&s)
		return s
	}
	for _, c := range []struct {
		name  string
		state ownerReadState
		used  int
		want  []bool // for a's call a minute before at, a's ten minutes after, b's own a minute before
	}{
		{"open session with pages left", open, 0, []bool{true, false, false}},
		{"budget spent, page still scheduled", with(func(s *ownerReadState) { s.pending = true }), 1, []bool{true, false, false}},
		{"budget spent, nothing scheduled", open, 1, []bool{false, false, false}},
		{"page being consumed, newer items in it", with(func(s *ownerReadState) {
			s.pending, s.reading, s.pageNewest = true, true, at.Add(6*time.Minute)
		}), 1, []bool{true, true, false}},
		{"page being consumed, nothing newer in it", with(func(s *ownerReadState) {
			s.pending, s.reading, s.pageNewest = true, true, at.Add(-time.Hour)
		}), 1, []bool{true, false, false}},
		{"not read yet, listed as changed after the later call", with(func(s *ownerReadState) {
			s.oldestTS, s.target.updated = time.Time{}, at.Add(6*time.Minute)
		}), 0, []bool{true, true, false}},
		{"not read yet, listed as changed before the later call", with(func(s *ownerReadState) {
			s.oldestTS, s.target.updated = time.Time{}, at
		}), 0, []bool{true, false, false}},
		{"not read yet, no change time", with(func(s *ownerReadState) { s.oldestTS = time.Time{} }), 0, []bool{true, true, false}},
		{"Persona conversation not read yet", with(func(s *ownerReadState) { s.oldestTS, s.target.persona = time.Time{}, true }), 0,
			[]bool{false, false, false}},
		{"done", with(func(s *ownerReadState) { s.done = true }), 0, []bool{false, false, false}},
	} {
		e := ownerEvidence{calls: make([]ownerCall, 0, 8)}
		e.calls = append(e.calls, call("a", -time.Minute), call("a", 10*time.Minute), call("b", -time.Minute))
		retain := &ownerRetain{limit: ownerRetainBytes}
		for _, x := range e.calls {
			retain.charge(ownerCallBytes(x, retain.limit))
		}
		want := map[string]bool{}
		for i, keep := range c.want {
			want[fmt.Sprint(e.calls[i].session, e.calls[i].at)] = keep
		}
		e.prune(nil, []ownerReadState{c.state}, map[string]int{"b": c.used}, 1, retain)
		kept := 0
		for _, x := range e.calls {
			if !want[fmt.Sprint(x.session, x.at)] {
				t.Errorf("%s: kept %s's call at %v", c.name, x.session, x.at)
			}
			kept++
		}
		for _, keep := range want {
			if keep {
				kept--
			}
		}
		if kept != 0 {
			t.Errorf("%s: %d calls fewer or more than expected: %+v", c.name, kept, e.calls)
		}
		for i, x := range e.calls[len(e.calls):cap(e.calls)] {
			if x != (ownerCall{}) {
				t.Errorf("%s: spare slot %d still holds a dropped call's words (%d bytes)", c.name, i, len(x.words))
			}
		}
		if want := ownerCallBytes(call("a", 0), retain.limit) * len(e.calls); retain.used != want {
			t.Errorf("%s: %d bytes charged for %d calls, want %d", c.name, retain.used, len(e.calls), want)
		}
	}

	// A slice the prune leaves mostly empty is replaced, so its spare capacity does not stay behind.
	e := ownerEvidence{calls: make([]ownerCall, 0, 1024)}
	for i := range 1000 {
		e.calls = append(e.calls, call("a", 10*time.Minute+time.Duration(i)*time.Second))
	}
	e.calls = append(e.calls, call("a", -time.Hour))
	retain := &ownerRetain{limit: ownerRetainBytes}
	e.prune(nil, []ownerReadState{open}, map[string]int{"b": 0}, 1, retain)
	if len(e.calls) != 1 || cap(e.calls) > 4*ownerEvidencePruneEvery {
		t.Fatalf("after the prune %d calls in a slice of capacity %d", len(e.calls), cap(e.calls))
	}
}

// The retained-result limit reached inside a computer's last budgeted page is named for what it is, not as a page
// budget that ran out.
func TestOwnerRetainLimitInTheLastBudgetedPage(t *testing.T) {
	from := ownerT0
	read := func(context.Context, string, string, int) (ownerPage, error) {
		return ownerPage{Items: []proto.Item{ownerText(2, from.Add(time.Minute), "A retained owner line."),
			ownerText(3, from.Add(2*time.Minute), strings.Repeat("A second, longer owner line. ", 200))}, HasMore: true}, nil
	}
	target := ownerTarget{machine: "one", machineName: "One", session: "a", title: "A"}
	sc := ownerScanBounded(context.Background(), []ownerTarget{target}, from, from.Add(time.Hour), read, nil, 1, 1,
		ownerLineWordsMax, 4096)
	if !sc.limited || len(sc.lines) != 1 {
		t.Fatalf("the cap was not reached inside the page: limited=%v lines=%d", sc.limited, len(sc.lines))
	}
	if len(sc.incomplete) != 1 || !strings.Contains(sc.incomplete[0].text, "retained-result limit ran out") {
		t.Fatalf("gap %v", sc.incomplete)
	}
}

// An item later than the frontier the last prune assumed for its session is counted, for the reader to log.
func TestOwnerItemNewerThanItsFrontierIsCounted(t *testing.T) {
	at := ownerT0.Add(time.Hour)
	pages := map[string][]ownerPage{
		"r": {
			{Items: []proto.Item{ownerText(5, at, "The newest page's line.")}},
			{Items: []proto.Item{ownerText(2, at.Add(20*time.Minute), "An older page with a later time.")}},
		},
		"s": {{Items: ownerFillerCalls(1, 40, at.Add(-time.Hour))}},
	}
	targets := []ownerTarget{{machine: "r", session: "r"}, {machine: "s", session: "s"}}
	sc := ownerScanBounded(context.Background(), targets, ownerT0, ownerT0.Add(3*time.Hour), ownerPagedRead(pages), nil, 10, 1,
		ownerLineWordsMax, ownerRetainBytes)
	if sc.disordered != 1 {
		t.Fatalf("%d items counted newer than their frontier, want 1", sc.disordered)
	}
}

// A prune in the middle of a session's page assumes the page's newest item as its frontier; that does not lift the
// lower frontier an earlier prune let calls go on (the session list's stale change time), so the page's later line past
// it is still counted.
func TestOwnerMidPagePruneKeepsTheLowestFrontier(t *testing.T) {
	u := ownerT0.Add(2 * time.Hour)
	b := append(ownerFillerCalls(1, 36, u.Add(-40*time.Minute)), ownerText(40, u.Add(20*time.Minute), "A line newer than its session list said."))
	pages := map[string][]ownerPage{
		"r": {{Items: ownerFillerCalls(1, 36, u.Add(-50*time.Minute))}}, // read first and pruned while b is still unread
		"b": {{Items: b}},                                               // pruned again in the middle of its page
	}
	targets := []ownerTarget{{machine: "b", session: "b", updated: u}, {machine: "r", session: "r"}}
	sc := ownerScanBounded(context.Background(), targets, ownerT0, ownerT0.Add(4*time.Hour), ownerPagedRead(pages), nil, 10, 1,
		ownerLineWordsMax, ownerRetainBytes)
	if sc.disordered < 1 {
		t.Fatalf("%d items counted newer than their frontier: the mid-page prune lifted the frontier an earlier one used", sc.disordered)
	}
}

// A line newer than the frontier a prune let its sender's call go on, with no sender found, is unverified, never
// owner_typed: whatever the read let go, the line's source is never a stronger claim than a read that kept every call
// would make. With a change time that bounds the line, the same call is kept and proves it.
func TestOwnerLineNewerThanAPrunedFrontierIsUnverified(t *testing.T) {
	u := ownerT0.Add(2 * time.Hour)
	words := "Please draft the release notes for the billing service before the review."
	sender := append([]proto.Item{ownerToolUse(1, u.Add(15*time.Minute), "Bash", map[string]any{"command": "herdr prompt p1 '" + words + "'"})},
		ownerFillerCalls(2, 40, u.Add(-40*time.Minute))...)
	pages := map[string][]ownerPage{
		"s": {{Items: sender}},
		"b": {{Items: []proto.Item{ownerText(1, u.Add(16*time.Minute), words)}}},
	}
	for _, c := range []struct {
		name    string
		updated time.Time
		want    string
	}{
		{"listed change time older than the line", u, ownerSourceUnverified},
		{"listed change time of the line", u.Add(16 * time.Minute), ownerSourceAgent},
	} {
		targets := []ownerTarget{{machine: "s", session: "s", updated: u.Add(30 * time.Minute)}, {machine: "b", session: "b", updated: c.updated}}
		sc := ownerScanBounded(context.Background(), targets, ownerT0, ownerT0.Add(4*time.Hour), ownerPagedRead(pages), nil, 10, 1,
			ownerLineWordsMax, ownerRetainBytes)
		// The line's computer was searched: only the prune can leave it without a sender.
		sc.disk = ownerDisk{searched: map[string]bool{"b": true}}
		if got := ownerRowSource(sc, "Please draft"); got != c.want {
			t.Fatalf("%s: the line is %q, want %q", c.name, got, c.want)
		}
	}
}

// Lines of one session share one copy of its target, made for that session alone: never another session's, never the
// caller's target list.
func TestOwnerLinesShareOnlyTheirSessionsTarget(t *testing.T) {
	at := ownerT0.Add(time.Hour)
	pages := map[string][]ownerPage{}
	targets := []ownerTarget{{machine: "a", machineName: "A", session: "a", title: "A"}, {machine: "b", machineName: "B", session: "b", title: "B"}}
	for _, m := range []string{"a", "b"} {
		pages[m] = []ownerPage{{Items: []proto.Item{ownerText(1, at, "First line of session "+m+"."),
			ownerText(2, at.Add(time.Minute), "Second line of session "+m+".")}}}
	}
	sc := ownerScanBounded(context.Background(), targets, ownerT0, ownerT0.Add(2*time.Hour), ownerPagedRead(pages), nil, 10,
		ownerReaders, ownerLineWordsMax, ownerRetainBytes)
	if len(sc.lines) != 4 {
		t.Fatalf("%d lines, want 4", len(sc.lines))
	}
	by := map[string]*ownerTarget{}
	for _, l := range sc.lines {
		if l.target == nil || l.target.session != l.session {
			t.Fatalf("line of %s holds target %+v", l.session, l.target)
		}
		if p, ok := by[l.session]; ok && p != l.target {
			t.Fatalf("the lines of session %s hold two copies of its target", l.session)
		}
		by[l.session] = l.target
	}
	if by["a"] == by["b"] {
		t.Fatal("two sessions share one target copy")
	}
	for i := range targets {
		if by[targets[i].session] == &targets[i] {
			t.Fatalf("session %s's lines pin the caller's target list", targets[i].session)
		}
	}
}

// ownerUnpruned is what a read finds with every call kept to the end: the rule the online prune must agree with.
func ownerUnpruned(pages map[string][]ownerPage, targets []ownerTarget, from, until time.Time) *ownerScan {
	sc := &ownerScan{}
	for i := range targets {
		t := &targets[i]
		for _, p := range pages[t.machine+"/"+t.session] {
			typed := map[int]bool{}
			for _, pos := range transcript.UserInputPositions(p.Items) {
				typed[pos.Seq] = true
			}
			for _, it := range p.Items {
				if it.TS.Before(from.Add(-ownerLookback)) || !it.TS.Before(until) {
					continue
				}
				if it.Kind == proto.KindToolUse {
					sc.evidence.add(it, t.machine, t.session, t.machineName+" / "+t.title)
					continue
				}
				if it.Role != "user" || it.TS.Before(from) {
					continue
				}
				line := ownerLine{item: it, machine: t.machine, session: t.session, pane: t.pane, persona: t.persona, typedTurn: typed[it.Seq]}
				if l, ok := newOwnerScanned(line, t, ownerLineWordsMax); ok {
					sc.lines = append(sc.lines, l)
				}
			}
		}
	}
	sc.evidence.sort()
	return sc
}

// A window of hundreds of sessions, in no particular order, with Persona conversations among them: the first round
// already prunes (frontiers come from each session's listed change time), so the read keeps under the retained cap
// with no gap, and every row's source and why are those a read that keeps every call finds. The Persona conversations
// are listed as changed in the middle of the window and paged back over several pages: were their frontiers counted,
// every call older than the middle would stay until they are done, far over the cap. The prune's work stays within a
// fixed multiple of the calls, lines and sessions read.
func TestOwnerManySessionsFitTheRetainedCap(t *testing.T) {
	const sessions = 300
	end := ownerT0.Add(24 * time.Hour)
	mid := end.Add(-sessions * time.Minute) // the middle of the sessions' change times
	from, until := ownerT0, end.Add(time.Hour)
	words := func(i int) string {
		return fmt.Sprintf("Request %03d: rebase lane %03d, rerun the checks for %03d and post summary %03d.", i, i, i, i)
	}
	pages := map[string][]ownerPage{}
	var targets []ownerTarget
	for k := range sessions {
		i := (k * 7) % sessions // the order the list gives them in, unrelated to their change times
		u := end.Add(-time.Duration(i) * 2 * time.Minute)
		machine, session := fmt.Sprintf("m%d", i%3), fmt.Sprintf("s%d", i)
		var items []proto.Item
		for f := range 60 {
			items = append(items, ownerToolUse(f+1, u.Add(-30*time.Minute+time.Duration(f)*20*time.Second), "Bash",
				map[string]any{"command": fmt.Sprintf("make check %d %d %s", i, f, strings.Repeat("z", 1024))}))
		}
		// Sends the next (older) session's line, a minute before it arrives.
		items = append(items, ownerToolUse(61, u.Add(-4*time.Minute), "Bash", map[string]any{"command": "herdr prompt p1 '" + words(i+1) + "'"}))
		line := ownerText(62, u.Add(-time.Minute), words(i))
		line.ID = fmt.Sprintf("u%d", i)
		items = append(items, line)
		pages[machine+"/"+session] = []ownerPage{{Items: items}}
		targets = append(targets, ownerTarget{machine: machine, machineName: machine, session: session, title: "T", updated: u})
		if k%15 == 0 { // a Persona conversation, listed as changed in the middle of the window, with four pages
			p := fmt.Sprintf("p%d", i)
			var list []ownerPage
			for j := range 4 {
				list = append(list, ownerPage{Items: []proto.Item{ownerText(4-j, mid.Add(-time.Minute-time.Duration(j)*time.Hour),
					fmt.Sprintf("Persona conversation %s, page %d.", p, j))}})
			}
			pages[machine+"/"+p] = list
			targets = append(targets, ownerTarget{machine: machine, machineName: machine, session: p, title: "P", persona: true, updated: mid})
		}
	}
	read := func(_ context.Context, machine, session string, before int) (ownerPage, error) {
		return ownerPagedRead(map[string][]ownerPage{machine: pages[machine+"/"+session]})(context.Background(), machine, session, before)
	}
	sc := ownerScanBounded(context.Background(), targets, from, until, read, nil, ownerPageBudget, ownerReaders, ownerLineWordsMax, ownerRetainBytes)
	if sc.limited || len(sc.unread)+len(sc.incomplete) != 0 {
		t.Fatalf("limited=%v gaps=%v / %v", sc.limited, sc.unread, sc.incomplete)
	}
	got, _ := json.Marshal(ownerRowsOf(sc, nil, nil, time.UTC))
	want, _ := json.Marshal(ownerRowsOf(ownerUnpruned(pages, targets, from, until), nil, nil, time.UTC))
	if string(got) != string(want) {
		t.Fatalf("rows differ from an unpruned read:\n%s\n%s", got, want)
	}
	agents := 0
	for _, r := range ownerRowsOf(sc, nil, nil, time.UTC) {
		if r.Source == ownerSourceAgent {
			agents++
		}
	}
	if agents < sessions-1 || sc.disordered != 0 {
		t.Fatalf("%d agent rows, want at least %d; %d items out of order", agents, sessions-1, sc.disordered)
	}
	walked := sessions*61 + len(sc.lines) + len(targets)
	if sc.evidence.work > 64*walked {
		t.Fatalf("prune work %d for %d calls, lines and sessions", sc.evidence.work, walked)
	}
	t.Logf("%d sessions, %d calls of about 1 KiB read under a %d MiB cap; prune work %d for %d calls, lines and sessions",
		len(targets), sessions*61, ownerRetainBytes>>20, sc.evidence.work, walked)
}

// ownerBandFleet is a synthetic fleet read back in ten-minute bands: every session's page p covers the same band, with
// a large non-row item, a call that sends the next session's line of that band, fillers and one owner line.
type ownerBandFleet struct {
	machines, sessions, pages, fillers int
	end                                time.Time
	payload                            string // shared by every large item: big on the wire, not in the test's heap
	inflight, peak, reads, raw         atomic.Int64
}

func (f *ownerBandFleet) n() int { return f.machines * f.sessions }

func (f *ownerBandFleet) targets() []ownerTarget {
	var out []ownerTarget
	for m := range f.machines {
		for s := range f.sessions {
			id := fmt.Sprintf("m%d", m)
			out = append(out, ownerTarget{machine: id, machineName: id, session: fmt.Sprintf("s%d", s), title: "T"})
		}
	}
	return out
}

func (f *ownerBandFleet) words(x, p int) string {
	return fmt.Sprintf("Owner request %d on band %d: please review the change set and report back today.", x, p)
}

func (f *ownerBandFleet) per() int { return f.fillers + 3 }

func (f *ownerBandFleet) page(x, p int) ownerPage {
	start := f.end.Add(-time.Duration(p+1) * 10 * time.Minute)
	seq := (f.pages-1-p)*f.per() + 1
	items := []proto.Item{{ID: fmt.Sprintf("big-%d-%d", x, p), Seq: seq, TS: start.Add(30 * time.Second), Role: "assistant",
		Kind: proto.KindText, Text: f.payload}}
	next := (x + 1) % f.n()
	items = append(items, ownerToolUse(seq+1, start.Add(time.Minute), "Bash",
		map[string]any{"command": "herdr prompt p1 '" + f.words(next, p) + "'"}))
	for i := range f.fillers {
		items = append(items, ownerToolUse(seq+2+i, start.Add(2*time.Minute+time.Duration(i)*time.Second), "Bash",
			map[string]any{"command": fmt.Sprintf("make check %d %d %d %s", x, p, i, strings.Repeat("z", 1024))}))
	}
	line := ownerText(seq+2+f.fillers, start.Add(7*time.Minute), f.words(x, p))
	line.ID = fmt.Sprintf("u-%d-%d", x, p)
	items = append(items, line)
	f.raw.Add(int64(len(f.payload)))
	return ownerPage{Items: items, HasMore: p < f.pages-1}
}

func (f *ownerBandFleet) read(_ context.Context, machine, session string, before int) (ownerPage, error) {
	now := f.inflight.Add(1)
	defer f.inflight.Add(-1)
	for {
		peak := f.peak.Load()
		if now <= peak || f.peak.CompareAndSwap(peak, now) {
			break
		}
	}
	f.reads.Add(1)
	var m, s int
	fmt.Sscanf(machine+" "+session, "m%d s%d", &m, &s)
	p := 0
	if before > 0 {
		p = f.pages - 1 - (before-1)/f.per() + 1
	}
	return f.page(m*f.sessions+s, p), nil
}

func (f *ownerBandFleet) window() (time.Time, time.Time) {
	return f.end.Add(-time.Duration(f.pages)*10*time.Minute - time.Hour), f.end.Add(time.Hour)
}

// A window whose pages come to far more than the 64 MiB the read once inspected in all: mostly large items that
// never become rows and calls the prune can drop. Every page is read once, at most four requests at a time, under a
// retained cap of 3 MiB, with no gap; every line is there and proven by the call that sent it, as a serial read
// finds it.
func TestOwnerLargeWindowReadsEverythingWithinBounds(t *testing.T) {
	fleet := func() *ownerBandFleet {
		return &ownerBandFleet{machines: 4, sessions: 3, pages: 9, fillers: 40, end: ownerT0.Add(48 * time.Hour),
			payload: strings.Repeat("r", 1<<20)}
	}
	f := fleet()
	from, until := f.window()
	const retain = 3 << 20
	sc := ownerScanBounded(context.Background(), f.targets(), from, until, f.read, nil, 100, ownerReaders, ownerLineWordsMax, retain)
	if f.raw.Load() <= 96<<20 {
		t.Fatalf("the fixture served only %d bytes", f.raw.Load())
	}
	if sc.limited || len(sc.unread)+len(sc.incomplete) != 0 {
		t.Fatalf("limited=%v gaps=%v / %v", sc.limited, sc.unread, sc.incomplete)
	}
	if want := int64(f.n() * f.pages); f.reads.Load() != want {
		t.Fatalf("%d page reads, want %d", f.reads.Load(), want)
	}
	if p := f.peak.Load(); p > ownerReaders {
		t.Fatalf("%d requests in flight at once, over %d", p, ownerReaders)
	}
	rows := ownerRowsOf(sc, nil, nil, time.UTC)
	if len(rows) != f.n()*f.pages {
		t.Fatalf("%d rows, want %d", len(rows), f.n()*f.pages)
	}
	for _, r := range rows {
		if r.Source != ownerSourceAgent {
			t.Fatalf("row %q is %s: its sender's call was lost", r.Text, r.Source)
		}
	}
	g := fleet()
	serial := ownerScanBounded(context.Background(), g.targets(), from, until, g.read, nil, 100, 1, ownerLineWordsMax, retain)
	if !reflect.DeepEqual(serial, sc) {
		t.Fatal("the parallel read of the large window differs from the serial one")
	}
	t.Logf("served %d MiB in %d pages; %d lines, %d calls, retained cap %d MiB", f.raw.Load()>>20, f.reads.Load(),
		len(sc.lines), f.n()*f.pages*(f.fillers+1), retain>>20)
}

// The refresh compares only what is new: doubling the calls and lines of a read roughly doubles the pairs compared,
// where re-matching every line at each prune would quadruple them. The figures are logged for the PR.
func TestOwnerPruneWorkGrowsLinearly(t *testing.T) {
	run := func(pages int) (work, calls, lines int, took time.Duration) {
		f := &ownerBandFleet{machines: 4, sessions: 5, pages: pages, fillers: 10, end: ownerT0.Add(72 * time.Hour)}
		from, until := f.window()
		start := time.Now()
		sc := ownerScanBounded(context.Background(), f.targets(), from, until, f.read, nil, 10*pages, ownerReaders,
			ownerLineWordsMax, ownerRetainBytes)
		took = time.Since(start)
		if sc.limited || len(sc.unread)+len(sc.incomplete) != 0 || len(sc.lines) != f.n()*pages {
			t.Fatalf("pages %d: limited=%v lines=%d gaps=%v / %v", pages, sc.limited, len(sc.lines), sc.unread, sc.incomplete)
		}
		if pages == 150 {
			// What the read charged for the same line before it was judged on reading: the trimmed raw item and its
			// target, twice.
			l := sc.lines[0]
			raw := struct {
				line   ownerLine
				target *ownerTarget
			}{ownerLine{item: proto.Item{ID: l.item, Seq: l.seq, TS: l.at, Role: "user", Kind: proto.KindText, Text: l.verdict.text},
				machine: l.machine, session: l.session, typedTurn: true}, l.target}
			now, before := ownerLineBytes(l, ownerRetainBytes), 2*ownerSize(raw, ownerRetainBytes)
			t.Logf("one line is charged %d retained bytes (its session's target once %d more); the raw line was %d",
				now, ownerSize(*l.target, ownerRetainBytes), before)
			if now > before {
				t.Fatalf("a judged line costs %d bytes of the cap, more than the %d its raw line did", now, before)
			}
		}
		return sc.evidence.work, f.n() * pages * (f.fillers + 1), len(sc.lines), took
	}
	w1, c1, l1, t1 := run(75)
	w2, c2, l2, t2 := run(150)
	t.Logf("%d calls, %d lines: %d pairs compared in %v", c1, l1, w1, t1)
	t.Logf("%d calls, %d lines: %d pairs compared in %v", c2, l2, w2, t2)
	if w2 > 5*w1/2 {
		t.Fatalf("doubling the read multiplied the pairs compared by %.2f", float64(w2)/float64(w1))
	}
	if w2 > 64*(c2+l2) {
		t.Fatalf("%d pairs compared for %d calls and %d lines", w2, c2, l2)
	}
}
