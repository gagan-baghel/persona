package source

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestOwnerRetainLimitStopsAndReports(t *testing.T) {
	from, until := ownerT0, ownerT0.Add(time.Hour)
	target := ownerTarget{machine: "one", machineName: "One", session: "a", title: "A"}
	read := func(context.Context, string, string, int) (ownerPage, error) {
		return ownerPage{Items: []proto.Item{ownerText(1, from.Add(time.Minute), "A retained owner line.")}, HasMore: true}, nil
	}
	sc := ownerScanBounded(context.Background(), []ownerTarget{target}, from, until, read, nil, 20, 1,
		ownerLineWordsMax, 1)
	if !sc.limited || len(sc.lines) != 0 {
		t.Fatalf("retain cap did not stop before keeping the line: limited=%v lines=%d", sc.limited, len(sc.lines))
	}
	if len(sc.incomplete) != 1 || !strings.Contains(sc.incomplete[0].text, "retained-result limit ran out") {
		t.Fatalf("gap does not name the retain limit: %v", sc.incomplete)
	}
}

func TestOwnerManyCallsDoNotRetainTheirWords(t *testing.T) {
	from, until := ownerT0, ownerT0.Add(time.Hour)
	at := from.Add(5 * time.Minute)
	line := ownerText(1, at, "A single candidate line that needs no sender evidence.")
	calls := make([]proto.Item, 0, 400)
	for i := range 400 {
		calls = append(calls, ownerToolUse(i+1, at.Add(-time.Minute), "Bash", map[string]any{
			"command": fmt.Sprintf("unrelated %d %s", i, strings.Repeat("z", 1024)),
		}))
	}
	targets := []ownerTarget{
		{machine: "receiver", machineName: "Receiver", session: "r", title: "R"},
		{machine: "sender", machineName: "Sender", session: "s", title: "S"},
	}
	read := func(_ context.Context, machine, _ string, _ int) (ownerPage, error) {
		if machine == "receiver" {
			return ownerPage{Items: []proto.Item{line}}, nil
		}
		return ownerPage{Items: calls}, nil
	}
	// Far below the total size of all 400 calls: without online pruning this stops at the retain cap.
	sc := ownerScanBounded(context.Background(), targets, from, until, read, nil, 20, 2,
		ownerLineWordsMax, 512<<10)
	if sc.limited || len(sc.lines) != 1 {
		t.Fatalf("online evidence pruning did not release call words: limited=%v lines=%d gaps=%v/%v",
			sc.limited, len(sc.lines), sc.unread, sc.incomplete)
	}
	if len(sc.evidence.calls) != 0 {
		t.Fatalf("%d pending calls survived the final compaction", len(sc.evidence.calls))
	}
	if n := ownerSize(sc.evidence.proofs, 4096); n > 4096 {
		t.Fatalf("proof map retained %d bytes for one candidate line", n)
	}
}

func TestOwnerVeryLargeToolCallStillProvesASender(t *testing.T) {
	words := "Please deploy the release after the integration suite passes."
	at := ownerT0.Add(10 * time.Minute)
	call := ownerToolUse(1, at.Add(-time.Minute), "Bash", map[string]any{
		"command": "herdr prompt w1:p2 '" + words + "'",
		"padding": strings.Repeat("x", 2<<20),
	})
	pages := map[string]ownerPage{
		"mac": {Items: []proto.Item{ownerText(1, at, words)}},
		"hub": {Items: []proto.Item{call}},
	}
	read := func(_ context.Context, m, _ string, _ int) (ownerPage, error) { return pages[m], nil }
	targets := []ownerTarget{{machine: "mac", machineName: "Mac", session: "lane"}, {machine: "hub", machineName: "Hub", session: "main"}}
	// maxWords far below the call's size: the limit is for owner lines; a call keeps its clipped arguments.
	sc := ownerScanBounded(context.Background(), targets, ownerT0, ownerT0.Add(time.Hour), read, nil, 10, 2, 1024, ownerRetainBytes)
	if sc.limited || len(sc.unread)+len(sc.incomplete) != 0 {
		t.Fatalf("the large call left a gap: limited=%v %v / %v", sc.limited, sc.unread, sc.incomplete)
	}
	rows := ownerRowsOf(sc, nil, nil, time.UTC)
	if len(rows) != 1 || rows[0].Source != ownerSourceAgent {
		t.Fatalf("a tool input over the line limit stopped being evidence: %+v", rows)
	}
}

func TestOwnerAnswerCursorPagesFromHandoffWithoutRereading(t *testing.T) {
	from := ownerT0
	h := (&fakeHost{owners: true,
		machines: []fakeMachine{
			{id: "mac", name: "Mac", reachable: true, sessions: []proto.Session{
				{SessionID: "s", Title: "S", UpdatedAt: from.Add(time.Hour)},
			}},
			// The huge gap puts the finished scan over the retain limit without a large transcript fixture.
			{id: "off", name: strings.Repeat("x", ownerRetainBytes+1)},
		},
		pages: &ownerPages{items: map[string][]proto.Item{"mac/s": {
			ownerText(1, from.Add(time.Minute), "First owner message for cursor paging."),
			ownerText(2, from.Add(2*time.Minute), "Second owner message for cursor paging."),
		}}},
		senders: map[string]func(proto.SendersRequest) (proto.SendersResult, error){"mac": completeSearch},
	}).start(t)
	r := New(h)
	defer r.Close()
	window := map[string]any{"since": from.Format(time.RFC3339), "until": from.Add(24 * time.Hour).Format(time.RFC3339), "limit": 1}
	first, _, err := askOwner(t, r, context.Background(), window)
	if err != nil || first.NextCursor == "" || len(first.Messages) != 1 {
		t.Fatalf("first page: %+v %v", first, err)
	}
	reads := h.pages.calls.Load()
	window["cursor"] = first.NextCursor
	second, _, err := askOwner(t, r, context.Background(), window)
	if err != nil || len(second.Messages) != 1 || second.NextCursor != "" {
		t.Fatalf("second page: %+v %v", second, err)
	}
	if h.pages.calls.Load() != reads {
		t.Fatalf("cursor paging reread the fleet: %d page calls before, %d after", reads, h.pages.calls.Load())
	}
}
