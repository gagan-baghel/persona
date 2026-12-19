package supervisequeue

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

type testSignal struct {
	todo    string
	kind    string
	report  string
	key     string
	detail  string
	handoff bool
	at      time.Time
}

func (s testSignal) id() string {
	if s.kind == "report" {
		return s.todo + "|" + s.kind + ":" + s.report
	}
	return s.todo + "|" + s.kind
}

func testSignalMeta(s testSignal) SignalMeta {
	return DescribeSignal(s.todo, s.id(), s.kind, s.report, s.handoff, s.at)
}

func mergeTestSignal(older, newer testSignal) testSignal {
	if newer.kind == "report" && older.key != newer.key && older.detail != "" && older.detail != newer.detail {
		newer.detail = older.detail + " | " + newer.detail
	}
	if older.kind == "idle" && newer.kind == "idle" && older.handoff && !newer.handoff {
		newer.handoff = true
		newer.detail = older.detail
	}
	return newer
}

type testRelay struct {
	tool       string
	signals    []testSignal
	tried      bool
	doubted    bool
	withdrawn  bool
	todoDelID  string
	taskResID  string
	due        time.Time
	queuedAt   time.Time
	at         time.Time
	depth      int
	urgent     bool
	decisionAt time.Time
	tag        string
}

func testEligible(m testRelay) ([]testSignal, bool) {
	if m.tool != "supervise" || m.tried || m.doubted || m.withdrawn || m.todoDelID != "" || m.taskResID != "" || !m.due.IsZero() || len(m.signals) == 0 {
		return nil, false
	}
	return m.signals, true
}

func testItemMeta(m testRelay) QueueItemMeta {
	return DescribeQueueItem(m.queuedAt, m.at, m.depth, m.urgent, m.decisionAt)
}

func testRelayEqual(a, b testRelay) bool {
	return a.tool == b.tool && a.tag == b.tag && a.queuedAt.Equal(b.queuedAt) && a.at.Equal(b.at) &&
		a.tried == b.tried && a.urgent == b.urgent && slices.Equal(a.signals, b.signals)
}

func TestCompactSignalsHundredDuplicatesKeepsLatest(t *testing.T) {
	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	var in []testSignal
	for i := range 120 {
		in = append(in, testSignal{
			todo:   "todo_a",
			kind:   "overdue",
			key:    fmt.Sprintf("k-%03d", i),
			detail: fmt.Sprintf("overdue snapshot %03d", i),
			at:     base.Add(time.Duration(i) * time.Minute),
		})
	}
	got, stats := CompactSignals(in, testSignalMeta, mergeTestSignal)
	if len(got) != 1 {
		t.Fatalf("expected 1 signal after folding 120 duplicates, got %d: %+v", len(got), got)
	}
	if got[0].detail != "overdue snapshot 119" || got[0].key != "k-119" {
		t.Fatalf("expected newest snapshot 119, got %+v", got[0])
	}
	if stats.FoldedDuplicates() != 119 || stats.PrunedSuperseded() != 0 || !stats.Changed() {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestCompactSignalsOutOfOrderTimestampPreservesNewer(t *testing.T) {
	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	in := []testSignal{
		{todo: "todo_a", kind: "stalled", key: "k-new", detail: "newer", at: base.Add(30 * time.Minute)},
		{todo: "todo_a", kind: "stalled", key: "k-old", detail: "older", at: base.Add(5 * time.Minute)},
	}
	got, stats := CompactSignals(in, testSignalMeta, mergeTestSignal)
	if len(got) != 1 || got[0].detail != "newer" {
		t.Fatalf("older timestamp overwrote newer snapshot: %+v", got)
	}
	if stats.FoldedDuplicates() != 1 {
		t.Fatalf("expected 1 folded duplicate, got %+v", stats)
	}
}

func TestCompactSignalsPrunesSupersededTransientsSameTodoOnly(t *testing.T) {
	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	in := []testSignal{
		// Superseded transients on todo_a (older than review at +60m):
		{todo: "todo_a", kind: "stalled", key: "s1", detail: "stalled", at: base.Add(10 * time.Minute)},
		{todo: "todo_a", kind: "foreground_stalled", key: "fs1", detail: "fg stalled", at: base.Add(15 * time.Minute)},
		{todo: "todo_a", kind: "no_progress", key: "np1", detail: "no progress", at: base.Add(20 * time.Minute)},
		{todo: "todo_a", kind: "overdue", key: "ov1", detail: "overdue", at: base.Add(25 * time.Minute)},
		{todo: "todo_a", kind: "estimate_due", key: "ed1", detail: "estimate due", at: base.Add(30 * time.Minute)},
		{todo: "todo_a", kind: "report", report: "progress", key: "rp1", detail: "50% done", at: base.Add(35 * time.Minute)},
		{todo: "todo_a", kind: "idle", key: "i1", detail: "stopped early", at: base.Add(40 * time.Minute)},
		{todo: "todo_a", kind: "unjudged", key: "u1", detail: "unjudged", at: base.Add(45 * time.Minute)},
		{todo: "todo_a", kind: "interrupted", key: "int1", detail: "interrupted", at: base.Add(50 * time.Minute)},
		{todo: "todo_a", kind: "review_nudge", key: "rn1", detail: "nudge", at: base.Add(55 * time.Minute)},
		// Non-prunable decision/critical signals on todo_a MUST survive:
		{todo: "todo_a", kind: "report", report: "question", key: "rq1", detail: "need choice", at: base.Add(12 * time.Minute)},
		{todo: "todo_a", kind: "report", report: "blocked", key: "rb1", detail: "blocked on cred", at: base.Add(14 * time.Minute)},
		{todo: "todo_a", kind: "report", report: "done", key: "rd1", detail: "finished work", at: base.Add(58 * time.Minute)},
		{todo: "todo_a", kind: "ask", key: "ask1", detail: "card waiting", at: base.Add(16 * time.Minute)},
		{todo: "todo_a", kind: "stalled", report: "blocked", key: "sb1", detail: "runtime block", at: base.Add(18 * time.Minute)},
		// Superseding review on todo_a:
		{todo: "todo_a", kind: "review", key: "rev1", detail: "ready for review", at: base.Add(60 * time.Minute)},
		// Unrelated todo_b transient MUST NOT be pruned by todo_a's review:
		{todo: "todo_b", kind: "stalled", key: "b1", detail: "todo_b stalled", at: base.Add(5 * time.Minute)},
		{todo: "todo_b", kind: "overdue", key: "b2", detail: "todo_b overdue", at: base.Add(8 * time.Minute)},
	}

	// Note: todo_a has both ordinary stalled (key todo_a|stalled) and runtime-blocked stalled (also todo_a|stalled in test helper).
	// Give runtime-blocked stalled its own distinct key so both paths are tested independently.
	got, stats := CompactSignals(in, func(s testSignal) SignalMeta {
		k := s.id()
		if s.kind == "stalled" && s.report == "blocked" {
			k += ":runtime-block"
		}
		return DescribeSignal(s.todo, k, s.kind, s.report, s.handoff, s.at)
	}, mergeTestSignal)

	wantKeys := []string{
		"rq1", "rb1", "rd1", "ask1", "sb1", "rev1", "b1", "b2",
	}
	gotKeys := make([]string, 0, len(got))
	for _, s := range got {
		gotKeys = append(gotKeys, s.key)
	}
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("surviving keys mismatch:\ngot:  %v\nwant: %v", gotKeys, wantKeys)
	}
	if stats.PrunedSuperseded() != 10 {
		t.Fatalf("expected 10 pruned superseded transients, got %d", stats.PrunedSuperseded())
	}
}

func TestCompactSignalsReworkNewerTransientNotPrunedByOlderReview(t *testing.T) {
	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	in := []testSignal{
		{todo: "todo_a", kind: "review", key: "rev-old", detail: "round 1 review", at: base},
		{todo: "todo_a", kind: "stalled", key: "stall-new", detail: "round 2 stalled", at: base.Add(40 * time.Minute)},
	}
	got, stats := CompactSignals(in, testSignalMeta, mergeTestSignal)
	if len(got) != 2 || stats.PrunedSuperseded() != 0 {
		t.Fatalf("newer post-rework transient was wrongly pruned: got=%+v stats=%+v", got, stats)
	}
}

func TestCompactSignalsPreservesIdleHandoff(t *testing.T) {
	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	in := []testSignal{
		{todo: "todo_a", kind: "idle", key: "h1", detail: "handoff did not land", handoff: true, at: base},
		{todo: "todo_a", kind: "review", key: "r1", detail: "review", at: base.Add(10 * time.Minute)},
	}
	got, stats := CompactSignals(in, testSignalMeta, mergeTestSignal)
	if len(got) != 2 || stats.PrunedSuperseded() != 0 {
		t.Fatalf("idle handoff signal must never be cross-pruned: got=%+v stats=%+v", got, stats)
	}
}

func TestCollectBacklogChronologicalOrderAfterFrontLockedPromotion(t *testing.T) {
	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	// Simulate frontLocked promoting the Urgent T2 message to index 0 ahead of older T1 and newer T3,
	// with non-supervision and ineligible messages interleaved.
	queue := []testRelay{
		{
			tool: "supervise", tag: "t2-urgent",
			queuedAt: base.Add(20 * time.Minute), at: base.Add(20 * time.Minute), depth: 2,
			urgent: true, decisionAt: base.Add(20 * time.Minute),
			signals: []testSignal{
				{todo: "todo_a", kind: "stalled", key: "k2", detail: "t2", at: base.Add(20 * time.Minute)},
				{todo: "todo_a", kind: "needs_you", key: "ny", detail: "needs answer", at: base.Add(20 * time.Minute)},
			},
		},
		{tool: "conversation_send", tag: "peer-msg", queuedAt: base.Add(5 * time.Minute)},
		{
			tool: "supervise", tag: "t1-old",
			queuedAt: base.Add(10 * time.Minute), at: base.Add(10 * time.Minute), depth: 1,
			signals: []testSignal{
				{todo: "todo_a", kind: "stalled", key: "k1", detail: "t1", at: base.Add(10 * time.Minute)},
			},
		},
		{tool: "supervise", tag: "tried-skip", tried: true, queuedAt: base.Add(15 * time.Minute), signals: []testSignal{{todo: "todo_x", kind: "stalled", key: "tx"}}},
		{tool: "supervise", tag: "outbox-skip", todoDelID: "relay-outbox-1", queuedAt: base.Add(25 * time.Minute), signals: []testSignal{{todo: "todo_y", kind: "pr_merged", key: "ty"}}},
		{tool: "ask_answer", tag: "owner-answer", queuedAt: base.Add(26 * time.Minute)},
		{
			tool: "supervise", tag: "t3-newest",
			queuedAt: base.Add(30 * time.Minute), at: base.Add(30 * time.Minute), depth: 3,
			signals: []testSignal{
				{todo: "todo_a", kind: "stalled", key: "k3", detail: "t3", at: base.Add(30 * time.Minute)},
			},
		},
	}

	signals, absorbed, meta, stats := CollectBacklog(queue, testEligible, testItemMeta, testSignalMeta, mergeTestSignal)
	if len(absorbed) != 2 || absorbed[0].tag != "t1-old" || absorbed[1].tag != "t3-newest" {
		t.Fatalf("unexpected absorbed siblings: %+v", absorbed)
	}
	if stats.AbsorbedMessages() != 2 || stats.FoldedDuplicates() != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if len(signals) != 2 {
		t.Fatalf("expected 2 surviving signals (stalled t3 + needs_you), got %+v", signals)
	}
	if signals[0].kind != "stalled" || signals[0].detail != "t3" || signals[1].kind != "needs_you" {
		t.Fatalf("newest t3 snapshot did not win after frontLocked promotion: %+v", signals)
	}
	if !meta.QueuedAt().Equal(base.Add(10*time.Minute)) || meta.Depth() != 1 {
		t.Fatalf("earliest QueuedAt/Depth not preserved: %+v", meta)
	}
	if !meta.DecisionAt().Equal(base.Add(20 * time.Minute)) {
		t.Fatalf("earliest DecisionAt not preserved: %+v", meta)
	}
	if !meta.At().Equal(base.Add(30 * time.Minute)) {
		t.Fatalf("latest At not preserved: %+v", meta)
	}

	remaining, ok := RemoveAbsorbed(queue, absorbed, testRelayEqual)
	if !ok {
		t.Fatal("RemoveAbsorbed failed on unchanged queue")
	}
	wantTags := []string{"t2-urgent", "peer-msg", "tried-skip", "outbox-skip", "owner-answer"}
	gotTags := make([]string, 0, len(remaining))
	for _, m := range remaining {
		gotTags = append(gotTags, m.tag)
	}
	if !slices.Equal(gotTags, wantTags) {
		t.Fatalf("remaining queue order mismatch: got=%v want=%v", gotTags, wantTags)
	}
}

func TestRemoveAbsorbedAbortsOnConcurrentMutationAndPreservesTailAppends(t *testing.T) {
	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	dup := testRelay{tool: "supervise", tag: "dup", queuedAt: base, signals: []testSignal{{todo: "t1", kind: "overdue", key: "k1"}}}
	q := []testRelay{
		{tool: "supervise", tag: "head"},
		dup,
		{tool: "conversation_send", tag: "keep-mid"},
		dup,
		{tool: "conversation_send", tag: "tail-appended-later"},
	}

	// Removing both identical duplicates leaves head, keep-mid, and tail-appended-later intact.
	rem, ok := RemoveAbsorbed(q, []testRelay{dup, dup}, testRelayEqual)
	if !ok || len(rem) != 3 || rem[0].tag != "head" || rem[1].tag != "keep-mid" || rem[2].tag != "tail-appended-later" {
		t.Fatalf("unexpected remaining after 1-to-1 duplicate removal: ok=%v rem=%+v", ok, rem)
	}

	// Mutating one absorbed entry causes fail-closed abort.
	mutated := slices.Clone(q)
	mutated[3].tag = "changed-concurrently"
	if rem, ok := RemoveAbsorbed(mutated, []testRelay{dup, dup}, testRelayEqual); ok || rem != nil {
		t.Fatalf("expected fail-closed abort on concurrent mutation, got ok=%v rem=%+v", ok, rem)
	}
}

func TestJoinTurnReportsAndSortEntries(t *testing.T) {
	entries := []prompts.SuperviseEntry{
		{ID: "t1", Kind: "report", Report: "done", Said: "finished", Evidence: []string{"test-pass"}, Step: 3, Steps: 3},
		{ID: "t1", Kind: "review", Evidence: []string{"pr-link"}},
		{ID: "t2", Kind: "stalled"},
		{ID: "t3", Kind: "needs_you"},
		{ID: "t1", Kind: "agent_send_replies"},
	}
	joined := JoinTurnReports(entries)
	if len(joined) != 4 || joined[0].Kind != "review" || joined[0].Reported != "done" || joined[0].Said != "finished" || len(joined[0].Evidence) != 2 {
		t.Fatalf("JoinTurnReports mismatch: %+v", joined)
	}
	coalesced := CoalesceAgentSendReplyEntries(joined)
	if len(coalesced) != 3 {
		t.Fatalf("CoalesceAgentSendReplyEntries should drop covered t1 agent_send_replies: %+v", coalesced)
	}
	sorted := SortEntries(coalesced)
	if sorted[0].Kind != "needs_you" || sorted[1].Kind != "review" || sorted[2].Kind != "stalled" {
		t.Fatalf("SortEntries priority mismatch: %+v", sorted)
	}
}

func TestCompactBacklogConcurrentRace(t *testing.T) {
	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	orig := make([]testRelay, 0, 105)
	for i := range 100 {
		orig = append(orig, testRelay{
			tool: "supervise", tag: fmt.Sprintf("sup-%03d", i),
			queuedAt: base.Add(time.Duration(i) * time.Second),
			at:       base.Add(time.Duration(i) * time.Second),
			signals: []testSignal{
				{todo: "todo_a", kind: "overdue", key: fmt.Sprintf("k-%d", i), detail: fmt.Sprintf("d-%d", i), at: base.Add(time.Duration(i) * time.Second)},
			},
		})
	}
	orig = append(orig, testRelay{tool: "conversation_send", tag: "user-chat"})

	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := slices.Clone(orig)
			sigs, abs, _, stats := CollectBacklog(q, testEligible, testItemMeta, testSignalMeta, mergeTestSignal)
			if len(sigs) != 1 || sigs[0].detail != "d-99" || stats.AbsorbedMessages() != 99 {
				t.Errorf("unexpected concurrent compaction: sigs=%+v stats=%+v", sigs, stats)
				return
			}
			rem, ok := RemoveAbsorbed(q, abs, testRelayEqual)
			if !ok || len(rem) != 2 || rem[1].tag != "user-chat" {
				t.Errorf("unexpected concurrent removal: ok=%v len=%d", ok, len(rem))
			}
		}()
	}
	wg.Wait()
}
