package attentionmetrics

import (
	"math"
	"testing"
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

var testNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func fullInput() input {
	return input{
		now: testNow, confirmations: map[int][]db.ConfirmationCount{},
		confirmationState: map[int]sourceState{7: stateAvailable, 30: stateAvailable},
		acceptance:        map[string]acceptanceAsk{},
		states: sourceStates{
			todos: stateAvailable, decisions: stateAvailable,
			acceptance: stateAvailable, reopens: stateAvailable, reconcile: stateAvailable,
		},
	}
}

func at(hoursAgo float64) time.Time {
	return testNow.Add(-time.Duration(hoursAgo * float64(time.Hour)))
}

func TestManagerWindowsLeaveInterruptionsUnavailable(t *testing.T) {
	got := build(fullInput())
	for _, window := range []w.AttentionWindow{got.Window7, got.Window30} {
		if window.Sources.Interruptions != w.AttentionSourceUnavailable || window.Interruptions.Total != 0 || len(window.Interruptions.Daily) != 0 {
			t.Fatalf("manager must not synthesize hub interruptions: %+v", window)
		}
	}
	if want := windowStart(testNow, 7); !got.Window7.Since.Equal(want) || got.Window7.Days != 7 {
		t.Fatalf("7d start = %s days=%d, want %s", got.Window7.Since, got.Window7.Days, want)
	}
	if want := windowStart(testNow, 30); !got.Window30.Since.Equal(want) || got.Window30.Days != 30 {
		t.Fatalf("30d start = %s days=%d, want %s", got.Window30.Since, got.Window30.Days, want)
	}
}

func TestConfirmationsAndTodoClosureWindows(t *testing.T) {
	in := fullInput()
	in.confirmations[7] = []db.ConfirmationCount{{AutoAuthorized: 2, UserNotified: 1}}
	in.confirmations[30] = []db.ConfirmationCount{{AutoAuthorized: 5, UserNotified: 3}}
	in.todos = []db.AttentionTodo{
		{ID: "owner", DoneAt: (windowStart(testNow, 7))},
		{ID: "auto", DoneAt: (testNow), DoneBy: db.DoneByAuto},
		{ID: "review", DoneAt: (at(8 * 24)), DoneBy: db.DoneByReview},
		{ID: "cancelled", DoneAt: (at(2 * 24)), DoneBy: db.DoneByCancelled},
		{ID: "failed", DoneAt: (at(24)), Failed: true},
		{ID: "old", DoneAt: (windowStart(testNow, 30).Add(-time.Second))},
		{ID: "todo_ask_open", CreatedAt: at(48)},
	}
	got := build(in)
	if got.Window7.Confirmations.AutoAuthorized != 2 || got.Window7.Confirmations.UserNotified != 1 ||
		got.Window30.Confirmations.AutoAuthorized != 5 || got.Window30.Confirmations.UserNotified != 3 {
		t.Fatalf("confirmations = %+v/%+v", got.Window7.Confirmations, got.Window30.Confirmations)
	}
	if got.Window7.Todos.TotalClosed != 3 || got.Window7.Todos.OwnerClosed != 1 || got.Window7.Todos.AutoClosed != 1 || got.Window7.Todos.OtherClosed != 1 {
		t.Fatalf("7d todos = %+v", got.Window7.Todos)
	}
	if got.Window30.Todos.TotalClosed != 4 || got.Window30.Todos.ReviewClosed != 1 {
		t.Fatalf("30d todos = %+v", got.Window30.Todos)
	}
}

func TestQueueAgesAndOwnerResponseMedians(t *testing.T) {
	in := fullInput()
	in.todos = []db.AttentionTodo{{ID: "todo_ask_a", CreatedAt: at(48), Open: true, Lifecycle: "expired"}}
	in.askTodos = []storedAskTodo{{TodoID: "todo_ask_a", AskedAt: at(8 * 24)}}
	in.decisions = []db.AttentionDecisionResponse{
		{TodoID: "todo_d7", QuestionAt: at(26), AskedAt: at(25), AnsweredAt: at(24)},
		{TodoID: "todo_d30", QuestionAt: at(10*24 + 3), AskedAt: at(10*24 + 2), AnsweredAt: at(10 * 24)},
		{TodoID: "todo_negative", QuestionAt: at(3), AskedAt: at(2), AnsweredAt: at(3)},
		{TodoID: "todo_old", QuestionAt: at(40*24 + 1), AskedAt: at(40 * 24), AnsweredAt: at(39 * 24)},
	}
	in.acceptance = map[string]acceptanceAsk{
		"accept-pending":     {AskedAt: at(2)},
		"decide-pending":     {AskedAt: at(40 * 24), Outcome: "decide"},
		"supervisor-pending": {AskedAt: at(3), BySupervisor: true},
		"reply-pending":      {AskedAt: at(3), AgentReply: map[string]any{"state": "waiting"}},
		"default-pending":    {AskedAt: at(3), ByDefault: true},
		"withdrawn-pending":  {AskedAt: at(3), WithdrawnAt: at(2)},
		"superseded-pending": {AskedAt: at(3), Superseded: true},
		"accepted":           {AskedAt: at(3), AcceptedAt: at(1)},
		"accepted-auto":      {AskedAt: at(4), AcceptedAt: at(1), ByAssistant: true},
		"accepted-decision":  {AskedAt: at(48.5), AcceptedAt: at(48), WhyOwner: "irreversible"},
	}
	got := build(in)
	q := got.Window7.Queue
	if q.DecisionPending != 2 || q.AcceptancePending != 1 || q.ExpiredDecisionPending != 1 {
		t.Fatalf("pending = %+v", q)
	}
	if len(q.AgeBuckets) != 4 || q.AgeBuckets[0].Acceptance != 1 || q.AgeBuckets[2].Decision != 1 || q.AgeBuckets[3].Decision != 1 {
		t.Fatalf("age buckets = %+v", q.AgeBuckets)
	}
	if q.DecisionResponseSamples != 2 || q.MedianDecisionResponseSeconds != 1800 {
		t.Fatalf("7d decision responses = %+v", q)
	}
	if q.AcceptanceResponseSamples != 1 || q.MedianAcceptanceResponseSeconds != 7200 || q.ResponseSamples != 3 || q.MedianResponseSeconds != 3600 {
		t.Fatalf("7d combined responses = %+v", q)
	}
	q30 := got.Window30.Queue
	if q30.DecisionResponseSamples != 3 || q30.MedianDecisionResponseSeconds != 3600 || q30.ResponseSamples != 4 || q30.MedianResponseSeconds != 3600 {
		t.Fatalf("30d responses = %+v", q30)
	}
}

func TestResponseSamplesDeduplicateLedgerAndAcceptance(t *testing.T) {
	in := fullInput()
	roundA, roundB := at(20), at(50)
	in.decisions = []db.AttentionDecisionResponse{
		// One physical card answer leaves multiple ledger rows: retain its first response (one hour).
		{TodoID: "todo_a", QuestionAt: roundA, AskedAt: at(19), AnsweredAt: at(18)},
		{TodoID: "todo_a", QuestionAt: roundA, AskedAt: at(19), AnsweredAt: at(9)},
		// A different ask round on the same todo is a distinct response (two hours).
		{TodoID: "todo_a", QuestionAt: roundB, AskedAt: at(49), AnsweredAt: at(47)},
		{TodoID: "todo_invalid", QuestionAt: at(4), AskedAt: at(3), AnsweredAt: at(4)},
	}
	in.acceptance = map[string]acceptanceAsk{
		// The acceptance write for round A has JSON nanoseconds but the same Postgres-microsecond round.
		"todo_a":          {AskedAt: roundA.Add(400 * time.Nanosecond), AcceptedAt: at(8), WhyOwner: "irreversible"},
		"todo_c":          {AskedAt: at(5), AcceptedAt: at(1), Outcome: "decide"},
		"todo_accept":     {AskedAt: at(10), AcceptedAt: at(2)},
		"todo_default":    {AskedAt: at(8), AcceptedAt: at(2), ByDefault: true},
		"todo_withdraw":   {AskedAt: at(8), AcceptedAt: at(2), WithdrawnAt: at(2), Outcome: "decide"},
		"todo_superseded": {AskedAt: at(8), AcceptedAt: at(2), Superseded: true, Outcome: "decide"},
	}
	q := build(in).Window7.Queue
	if q.DecisionResponseSamples != 3 || q.MedianDecisionResponseSeconds != 7200 {
		t.Fatalf("deduplicated decision samples = %+v, want 3 with 2h median", q)
	}
	if q.AcceptanceResponseSamples != 1 || q.MedianAcceptanceResponseSeconds != 8*3600 {
		t.Fatalf("acceptance samples = %+v, want one 8h owner response", q)
	}
	if q.ResponseSamples != 4 || q.MedianResponseSeconds != 7200 {
		t.Fatalf("combined unique samples = %+v, want 4 with 2h median", q)
	}
}

func TestQualityGuardrails(t *testing.T) {
	in := fullInput()
	in.todos = []db.AttentionTodo{
		{ID: "a", DoneAt: (at(24)), DoneBy: db.DoneByAuto},
		{ID: "b", DoneAt: (at(8 * 24)), DoneBy: db.DoneByReview},
		{ID: "c", DoneAt: (at(24))},
	}
	in.reopens = []db.WorkEvent{
		{Kind: todoReopenedEvent, At: at(2), Detail: map[string]any{"todo": "a", "done_by": "auto"}},
		{Kind: todoReopenedEvent, At: at(1), Detail: map[string]any{"todo": "a", "done_by": "auto"}},
		{Kind: todoReopenedEvent, At: at(8 * 24), Detail: map[string]any{"todo": "d", "done_by": "review"}},
		{Kind: todoReopenedEvent, At: at(2), Detail: map[string]any{"todo": "c", "done_by": ""}},
		{Kind: "other", At: at(2), Detail: map[string]any{"todo": "x", "done_by": "auto"}},
	}
	in.reconcile = []db.AttentionReconcileProposal{
		{CreatedAt: at(24), Status: "confirmed"},
		{CreatedAt: at(24), Status: "dismissed"},
		{CreatedAt: at(24), Status: "pending"},
		{CreatedAt: at(8 * 24), Status: "dismissed"},
		{CreatedAt: at(40 * 24), Status: "dismissed"},
	}
	got := build(in)
	g7 := got.Window7.Guardrails
	if !g7.AutoClose.Available || g7.AutoClose.Closed != 1 || g7.AutoClose.Reopened != 1 || g7.AutoClose.ReopenRate == nil || *g7.AutoClose.ReopenRate != 1 {
		t.Fatalf("7d auto-close guardrail = %+v", g7.AutoClose)
	}
	g30 := got.Window30.Guardrails
	if g30.AutoClose.Closed != 3 || g30.AutoClose.Reopened != 2 || g30.AutoClose.ReopenRate == nil || math.Abs(*g30.AutoClose.ReopenRate-2.0/3.0) > 1e-9 {
		t.Fatalf("30d auto-close guardrail = %+v", g30.AutoClose)
	}
	if g7.Reconcile.Proposed != 3 || g7.Reconcile.Confirmed != 1 || g7.Reconcile.Dismissed != 1 || g7.Reconcile.Pending != 1 || g7.Reconcile.DismissalRate == nil || *g7.Reconcile.DismissalRate != 0.5 {
		t.Fatalf("7d reconcile = %+v", g7.Reconcile)
	}
	if g30.Reconcile.Proposed != 4 || g30.Reconcile.Dismissed != 2 || g30.Reconcile.DismissalRate == nil || math.Abs(*g30.Reconcile.DismissalRate-2.0/3.0) > 1e-9 {
		t.Fatalf("30d reconcile = %+v", g30.Reconcile)
	}
}

func TestEmptyAndPartialSources(t *testing.T) {
	got := build(input{now: testNow})
	for _, window := range []w.AttentionWindow{got.Window7, got.Window30} {
		if window.Sources.Interruptions != w.AttentionSourceUnavailable || window.Sources.Reconcile != w.AttentionSourceUnavailable {
			t.Fatalf("empty sources = %+v", window.Sources)
		}
		if window.Guardrails.AutoClose.Available || window.Guardrails.AutoClose.ReopenRate != nil || window.Guardrails.Reconcile.Available || window.Guardrails.Reconcile.DismissalRate != nil {
			t.Fatalf("empty guardrails must be unknown, not zero rates: %+v", window.Guardrails)
		}
		if len(window.Interruptions.Daily) != 0 {
			t.Fatalf("unavailable interruptions drew an empty-but-authoritative axis: %+v", window.Interruptions.Daily)
		}
	}

	in := fullInput()
	in.states.reconcile = stateUnavailable
	in.states.reopens = stateUnavailable
	in.reconcile = []db.AttentionReconcileProposal{{CreatedAt: testNow, Status: "dismissed"}}
	partial := build(in).Window7
	if partial.Guardrails.Reconcile.Available || partial.Guardrails.Reconcile.Proposed != 0 || partial.Guardrails.AutoClose.Available {
		t.Fatalf("partial sources leaked unavailable values: %+v", partial.Guardrails)
	}
}
