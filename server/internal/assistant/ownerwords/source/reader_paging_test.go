package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The tests of #28295: one read of a window covers every computer, each computer within a budget of its own, what
// was not read is unread, and pages stay under the MCP boundary and follow a position that outlives a new read.

// askOwner runs the tool with args and decodes its answer, with the raw JSON.
func askOwner(t *testing.T, r *Reader, ctx context.Context, args map[string]any) (ownerResult, string, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	out, err := r.Answer(ctx, raw)
	if err != nil {
		return ownerResult{}, "", err
	}
	var res ownerResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("answer is not JSON (%v): %.200s", err, out)
	}
	return res, out, nil
}

// completeSearch is a node whose transcript search finds no sender and read every transcript.
func completeSearch(proto.SendersRequest) (proto.SendersResult, error) {
	return proto.SendersResult{Senders: []proto.SenderMatch{}, Stats: proto.SendersStats{Complete: true}}, nil
}

// A line the main chat typed into another computer's Agent is the Agent's whether the owner asks about every computer
// or only that one, and the computers' counts add up to the fleet's: before #28295 a query for one computer read only
// its sessions, missed the main chat's tool call on the hub's computer and counted the line as owner_typed.
func TestOwnerMessagesComputersAddUpToTheFleet(t *testing.T) {
	from := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	in := from.Add(30 * time.Hour)
	relayed := "Rebase the payments branch on main and run the integration suite."
	h := (&fakeHost{owners: true,
		persona: []proto.Session{{MachineID: "hub", SessionID: "main", Title: "Persona", UpdatedAt: in}},
		machines: []fakeMachine{
			{id: "hub", name: "Hub", reachable: true},
			{id: "studio", name: "Studio", reachable: true, sessions: []proto.Session{{SessionID: "api", Title: "API", Cwd: "/home/u/api", UpdatedAt: in}}},
			{id: "mac", name: "Mac", reachable: true, sessions: []proto.Session{{SessionID: "web", Title: "Web", Cwd: "/home/u/web", UpdatedAt: in}}},
		},
		pages: &ownerPages{items: map[string][]proto.Item{
			"hub/main": {
				ownerText(1, in.Add(-time.Hour), "Ask the API session to rebase before the release."),
				ownerToolUse(2, in.Add(-20*time.Second), "Bash", map[string]any{"command": "herdr agent prompt w3:p1 '" + relayed + "'"}),
			},
			"studio/api": {
				ownerText(1, in.Add(-2*time.Hour), "Why does the health check time out on staging?"),
				ownerText(2, in, relayed),
			},
			"mac/web": {ownerText(1, in.Add(time.Hour), "Make the empty state friendlier on the inbox page.")},
		}},
		senders: map[string]func(proto.SendersRequest) (proto.SendersResult, error){"hub": completeSearch, "studio": completeSearch, "mac": completeSearch},
	}).start(t)
	r := New(h)
	t.Cleanup(r.Close)
	window := map[string]any{"since": "2026-11-10", "until": "2026-12-10"}
	fleet, _, err := askOwner(t, r, context.Background(), window)
	if err != nil {
		t.Fatal(err)
	}
	if fleet.Counts[ownerSourceTyped] != 2 || fleet.Counts[ownerSourceAgent] != 1 || fleet.Counts[ownerSourceApp] != 1 {
		t.Fatalf("fleet counts %v", fleet.Counts)
	}
	reads := len(h.readList())
	sum := map[string]int{}
	for _, m := range []string{"hub", "Studio", "mac"} { // by id or by name
		args := map[string]any{"since": "2026-11-10", "until": "2026-12-10", "machine": m}
		res, _, err := askOwner(t, r, context.Background(), args)
		if err != nil {
			t.Fatal(err)
		}
		for src, n := range res.Counts {
			sum[src] += n
		}
		if m == "Studio" {
			for _, row := range res.Messages {
				if row.Text == relayed && row.Source != ownerSourceAgent {
					t.Errorf("asked about Studio alone, the relayed line is %s (%s)", row.Source, row.Why)
				}
				if row.Machine != "Studio" {
					t.Errorf("a row of %s in Studio's answer", row.Machine)
				}
			}
		}
	}
	for src, n := range fleet.Counts {
		if sum[src] != n {
			t.Errorf("%s: the computers add up to %d, the fleet has %d", src, sum[src], n)
		}
	}
	if again := len(h.readList()); again != reads {
		t.Errorf("asking per computer read the fleet again (%d reads, then %d)", reads, again)
	}
}

// Each computer is read within a budget of its own: a computer with a long session does not use up the pages of
// another. A session the read never reached is unread, one read part of the way incomplete, and a computer none of
// whose sessions was read is unread once, as a whole.
func TestOwnerScanBudgetIsPerComputer(t *testing.T) {
	from, until := ownerT0, ownerT0.Add(24*time.Hour)
	var long []proto.Item
	for i := 1; i <= 40; i++ { // twenty pages of two
		long = append(long, ownerText(i, from.Add(time.Duration(i)*time.Minute), fmt.Sprintf("Long session line %d.", i)))
	}
	pages := &ownerPages{items: map[string][]proto.Item{
		"busy/long":  long,
		"quiet/a":    {ownerText(1, from.Add(time.Hour), "Quiet line one.")},
		"quiet/b":    {ownerText(1, from.Add(2*time.Hour), "Quiet line two.")},
		"pair/one":   {ownerText(1, from.Add(time.Hour), "Pair line one.")},
		"pair/two":   {ownerText(1, from.Add(time.Hour), "Pair line two.")},
		"nothing/x":  {ownerText(1, from.Add(time.Hour), "Never read.")},
		"nothing/xx": {ownerText(1, from.Add(time.Hour), "Never read either.")},
	}}
	target := func(m, s string) ownerTarget {
		return ownerTarget{machine: m, machineName: strings.ToUpper(m[:1]) + m[1:], session: s, title: s}
	}
	// The busy session comes first, as the fleet's longest sessions often do; three pages for each computer.
	sc := ownerScanTargets(context.Background(), []ownerTarget{target("busy", "long"), target("quiet", "a"), target("quiet", "b")},
		from, until, pages.read, nil, 3)
	got := map[string]bool{}
	for _, l := range sc.lines {
		got[l.verdict.text] = true
	}
	if !got["Quiet line one."] || !got["Quiet line two."] {
		t.Fatalf("the quiet computer's lines were not read: %v", got)
	}
	if u := gapList(sc.unread, ""); len(u) != 0 {
		t.Fatalf("unread %q", u)
	}
	if inc := gapList(sc.incomplete, ""); len(inc) != 1 || !strings.HasPrefix(inc[0], "Busy / long (long): not read back") {
		t.Fatalf("incomplete %q", inc)
	}

	// One page for a computer of two one-page sessions: one is read, the other never reached.
	sc = ownerScanTargets(context.Background(), []ownerTarget{target("pair", "one"), target("pair", "two")}, from, until, pages.read, nil, 1)
	if u := gapList(sc.unread, ""); len(u) != 1 || !strings.Contains(u[0], "not read (the read's time or page budget ran out first)") ||
		len(sc.lines) != 1 {
		t.Fatalf("unread %q, %d lines", u, len(sc.lines))
	}
	// No page at all: the computer is unread as a whole, its sessions not listed one by one.
	sc = ownerScanTargets(context.Background(), []ownerTarget{target("nothing", "x"), target("nothing", "xx")}, from, until, pages.read, nil, 0)
	if u := gapList(sc.unread, ""); strings.Join(u, "|") != "Nothing: not read (the read's time or page budget ran out first)" {
		t.Fatalf("unread %q", u)
	}
	// A read whose time ran out before a computer answered: unread, not an empty computer.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sc = ownerScanTargets(ctx, []ownerTarget{target("quiet", "a")}, from, until, pages.read, nil, ownerPageBudget)
	if u := gapList(sc.unread, ""); len(u) != 1 || !strings.HasPrefix(u[0], "Quiet: not read") {
		t.Fatalf("unread after the deadline %q", u)
	}
}

// A page stays under the MCP boundary however long the messages are, next_cursor reaches every row once, and it
// still does after the window is read again with a message added before the cursor's place.
func TestOwnerMessagesPagesFitAndTheCursorReachesTheEnd(t *testing.T) {
	from := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	long := strings.Repeat("这一段话很长，", 300) // i18n-ignore: an invented long message; ownerTextMax clips it
	var items []proto.Item
	for i := 1; i <= 60; i++ {
		items = append(items, ownerText(i, from.Add(time.Duration(i)*time.Hour), fmt.Sprintf("%03d %s", i, long)))
	}
	h := (&fakeHost{owners: true,
		machines: []fakeMachine{{id: "mac", name: "Mac", reachable: true, sessions: []proto.Session{{SessionID: "web", Title: "Web", UpdatedAt: from.Add(100 * time.Hour)}}}},
		pages:    &ownerPages{items: map[string][]proto.Item{"mac/web": items}},
		senders:  map[string]func(proto.SendersRequest) (proto.SendersResult, error){"mac": completeSearch},
	}).start(t)
	r := New(h)
	t.Cleanup(r.Close)
	seen := map[string]int{}
	cursor, pagesRead := "", 0
	for {
		args := map[string]any{"since": "2026-11-10", "until": "2026-12-10", "limit": 200}
		if cursor != "" {
			args["cursor"] = cursor
		}
		res, raw, err := askOwner(t, r, context.Background(), args)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > 40<<10 {
			t.Fatalf("page %d is %d bytes, over what the MCP boundary passes whole", pagesRead, len(raw))
		}
		if want := 60 + min(max(pagesRead-1, 0), 1); res.Total != want {
			t.Fatalf("page %d: total %d, want %d", pagesRead, res.Total, want)
		}
		for _, row := range res.Messages {
			seen[row.Text[:3]]++
		}
		pagesRead++
		if pagesRead == 2 {
			// The read grows stale and the window is read again with one more message, before the cursor's place:
			// the pages go on from where they were, neither repeating nor skipping a row.
			r.mu.Lock()
			for _, sc := range r.scans {
				sc.at = sc.at.Add(-2 * ownerCacheTTL)
			}
			r.mu.Unlock()
			h.pages.mu.Lock()
			h.pages.items["mac/late"] = []proto.Item{ownerText(1, from.Add(30*time.Minute), "000 added later")}
			h.pages.mu.Unlock()
			h.machines[0].sessions = append(h.machines[0].sessions, proto.Session{SessionID: "late", Title: "Late", UpdatedAt: from.Add(time.Hour)})
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
		if pagesRead > 60 {
			t.Fatal("the cursor never reached the end")
		}
	}
	if pagesRead < 3 {
		t.Fatalf("%d pages: the rows were not cut by size", pagesRead)
	}
	for i := 1; i <= 60; i++ {
		if n := seen[fmt.Sprintf("%03d", i)]; n != 1 {
			t.Errorf("message %03d listed %d times", i, n)
		}
	}
	if seen["000"] != 0 {
		t.Errorf("the message added before the cursor's place was listed")
	}
	// A bare offset, as an older build's next_cursor, still pages (61 rows now); anything else is refused.
	res, _, err := askOwner(t, r, context.Background(), map[string]any{"since": "2026-11-10", "until": "2026-12-10", "limit": 1, "cursor": "60"})
	if err != nil || len(res.Messages) != 1 || res.Messages[0].Text[:3] != "060" {
		t.Fatalf("offset cursor: %+v %v (total %d)", res.Messages, err, res.Total)
	}
	if _, _, err := askOwner(t, r, context.Background(), map[string]any{"since": "2026-11-10", "until": "2026-12-10", "cursor": "not-a-cursor!"}); err == nil {
		t.Fatal("a cursor the tool never gave was accepted")
	}
}

// gapList is ownerGapList with the whole of ownerGapBytes to fill.
func gapList(gaps []ownerGap, machine string) []string {
	room := ownerGapBytes
	return ownerGapList(gaps, machine, &room)
}

// unread and incomplete list at most ownerListMax entries of the computer asked about, each clipped, then a count
// of the rest; long entries in four-byte characters stop the list at ownerGapBytes, and unread and incomplete share
// that room.
func TestOwnerGapListIsBounded(t *testing.T) {
	var gaps []ownerGap
	for i := range 30 {
		gaps = append(gaps, ownerGap{machine: "mac", text: fmt.Sprintf("Mac / s%02d: %s", i, strings.Repeat("x", 400))})
	}
	gaps = append(gaps, ownerGap{machine: "studio", text: "Studio: offline"})
	all := gapList(gaps, "")
	if len(all) != ownerListMax+1 || all[ownerListMax] != "… and 11 more" || len([]rune(all[0])) > ownerEntryMax+1 {
		t.Fatalf("%d entries, last %q, first %d runes", len(all), all[len(all)-1], len([]rune(all[0])))
	}
	if studio := gapList(gaps, "studio"); len(studio) != 1 || studio[0] != "Studio: offline" {
		t.Fatalf("studio %q", studio)
	}

	var wide []ownerGap
	for i := range 30 {
		wide = append(wide, ownerGap{machine: "mac", text: fmt.Sprintf("Mac / s%02d: %s", i, strings.Repeat("🛰", 400))})
	}
	sc := &ownerScan{unread: wide, incomplete: wide}
	unread, incomplete := ownerGapLists(sc, "")
	for _, list := range [][]string{unread, incomplete} {
		more := 0
		if _, err := fmt.Sscanf(list[len(list)-1], "… and %d more", &more); err != nil {
			t.Fatalf("the last entry %q does not count the rest", list[len(list)-1])
		}
		if len(list)-1+more != len(wide) {
			t.Fatalf("%d listed and %d counted of %d", len(list)-1, more, len(wide))
		}
		for _, e := range list {
			if len(e) > ownerEntryBytes {
				t.Fatalf("an entry of %d bytes", len(e))
			}
		}
	}
	b, _ := json.Marshal(map[string][]string{"unread": unread, "incomplete": incomplete})
	if len(b) > ownerGapBytes+64 || len(unread) < 4 || len(incomplete) < 4 {
		t.Fatalf("%d bytes; unread %d entries, incomplete %d: the room is not shared", len(b), len(unread), len(incomplete))
	}
	// What one list leaves, the other may take.
	unread, incomplete = ownerGapLists(&ownerScan{unread: wide[:1], incomplete: wide}, "")
	if len(unread) != 1 || len(incomplete) <= len(wide)/2 {
		t.Fatalf("unread %d entries, incomplete %d: incomplete did not get what unread left", len(unread), len(incomplete))
	}
}

// A computer fleet whose unread and incomplete lists are full of long titles in three- and four-byte characters still
// answers every page whole under the MCP boundary (48 KB), and next_cursor still reaches every row once: the rows
// get what the lists leave.
func TestOwnerMessagesFullGapListsStillFitTheBoundary(t *testing.T) {
	from := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	long := strings.Repeat("🛰这一段话很长，", 400) // i18n-ignore: an invented long message; ownerTextMax clips it
	var machines []fakeMachine
	items := map[string][]proto.Item{}
	senders := map[string]func(proto.SendersRequest) (proto.SendersResult, error){}
	incomplete := func(proto.SendersRequest) (proto.SendersResult, error) {
		return proto.SendersResult{Senders: []proto.SenderMatch{}, Stats: proto.SendersStats{Complete: false}}, nil
	}
	for m := range 25 {
		machines = append(machines, fakeMachine{id: fmt.Sprintf("off%02d", m), name: fmt.Sprintf("%02d %s", m, strings.Repeat("🛰", 300))})
		id := fmt.Sprintf("on%02d", m)
		machines = append(machines, fakeMachine{id: id, name: fmt.Sprintf("%02d %s", m, strings.Repeat("长", 300)), reachable: true, // i18n-ignore: an invented computer name
			sessions: []proto.Session{{SessionID: "s", Title: "S", UpdatedAt: from.Add(100 * time.Hour)}}})
		for k := 1; k <= 3; k++ {
			items[id+"/s"] = append(items[id+"/s"], ownerText(k, from.Add(time.Duration(m*3+k)*time.Hour), fmt.Sprintf("%s-%d %s", id, k, long)))
		}
		senders[id] = incomplete
	}
	r := New((&fakeHost{owners: true, machines: machines, pages: &ownerPages{items: items}, senders: senders}).start(t))
	t.Cleanup(r.Close)
	seen := map[string]int{}
	cursor, pages := "", 0
	for {
		args := map[string]any{"since": "2026-11-10", "until": "2026-12-10", "limit": 200}
		if cursor != "" {
			args["cursor"] = cursor
		}
		res, raw, err := askOwner(t, r, context.Background(), args)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) >= 48<<10 || len(raw) > ownerAnswerBytes {
			t.Fatalf("page %d is %d bytes (unread %d entries, incomplete %d): the MCP boundary would cut rows out of it",
				pages, len(raw), len(res.Unread), len(res.Incomplete))
		}
		if len(res.Unread) < 2 || len(res.Incomplete) < 2 || !strings.HasPrefix(res.Unread[len(res.Unread)-1], "… and ") ||
			!strings.HasPrefix(res.Incomplete[len(res.Incomplete)-1], "… and ") {
			t.Fatalf("the fixture's gap lists are not full: unread %d, incomplete %d", len(res.Unread), len(res.Incomplete))
		}
		for _, row := range res.Messages {
			seen[strings.Fields(row.Text)[0]]++
		}
		pages++
		if cursor = res.NextCursor; cursor == "" {
			break
		}
		if pages > 100 {
			t.Fatal("the cursor never reached the end")
		}
	}
	if len(seen) != 75 {
		t.Fatalf("%d rows seen of 75 over %d pages", len(seen), pages)
	}
	for k, n := range seen {
		if n != 1 {
			t.Errorf("%s listed %d times", k, n)
		}
	}
}

// A call that gives up does not stop the read of its window: it says so, the read goes on, and the next call gets
// that read rather than starting another.
func TestOwnerMessagesReadOutlivesTheCaller(t *testing.T) {
	from := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	hold := make(chan struct{})
	h := (&fakeHost{owners: true,
		machines: []fakeMachine{{id: "mac", name: "Mac", reachable: true, sessions: []proto.Session{{SessionID: "web", Title: "Web", UpdatedAt: from.Add(time.Hour)}}}},
		pages:    &ownerPages{items: map[string][]proto.Item{"mac/web": {ownerText(1, from.Add(time.Hour), "Ship the onboarding copy today.")}}, hold: hold},
		senders:  map[string]func(proto.SendersRequest) (proto.SendersResult, error){"mac": completeSearch},
	}).start(t)
	r := New(h)
	t.Cleanup(r.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	window := map[string]any{"since": "2026-11-10", "until": "2026-12-10"}
	if _, _, err := askOwner(t, r, ctx, window); !errors.Is(err, errStillReading) {
		t.Fatalf("a call that gave up: %v", err)
	}
	close(hold)
	res, _, err := askOwner(t, r, context.Background(), window)
	if err != nil || len(res.Messages) != 1 {
		t.Fatalf("the next call: %+v %v", res, err)
	}
	if n := h.pages.calls.Load(); n != 1 {
		t.Fatalf("%d reads of the one page: the window was read twice", n)
	}
}
