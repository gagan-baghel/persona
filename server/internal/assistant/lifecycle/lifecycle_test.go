package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

var testNow = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

type fakeLifecycleStore struct {
	mu           sync.Mutex
	rows         map[string]*db.TodoRow
	decisions    map[string][]db.TodoDecisionRow
	hasPolicy    bool
	policy       policy
	claimCalls   int
	lastLimit    int
	completed    []string
	claimErr     error
	decisionErr  error
	beforeUpdate func()
}

func newFakeStore(rows ...*db.TodoRow) *fakeLifecycleStore {
	f := &fakeLifecycleStore{rows: map[string]*db.TodoRow{}, decisions: map[string][]db.TodoDecisionRow{}}
	for _, row := range rows {
		f.rows[row.ID] = cloneRow(row)
	}
	return f
}

func (f *fakeLifecycleStore) Setting(_ context.Context, key string, out any) (bool, error) {
	if key != SettingsKey || !f.hasPolicy {
		return false, nil
	}
	raw, err := json.Marshal(f.policy)
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(raw, out)
}

func (f *fakeLifecycleStore) ClaimDueLifecycleTodos(_ context.Context, now time.Time, limit int) ([]db.TodoLifecycleClaim, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claimCalls++
	f.lastLimit = limit
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	var due []*db.TodoRow
	for _, row := range f.rows {
		if row.DoneAt != nil {
			continue
		}
		if row.ReviewAt == nil || !row.ReviewAt.After(now) ||
			row.ExpiresAt != nil && !row.ExpiresAt.After(now) &&
				(row.LastReviewedAt == nil || row.LastReviewedAt.Before(*row.ExpiresAt)) {
			due = append(due, row)
		}
	}
	// The real query orders by the least clock and limits atomically. ID order is enough for these fakes.
	for i := 0; i < len(due); i++ {
		for j := i + 1; j < len(due); j++ {
			if due[j].ID < due[i].ID {
				due[i], due[j] = due[j], due[i]
			}
		}
	}
	if len(due) > limit {
		due = due[:limit]
	}
	claims := make([]db.TodoLifecycleClaim, 0, len(due))
	for _, row := range due {
		previous := cloneTime(row.ReviewAt)
		lease := now.Add(5 * time.Minute)
		row.ReviewAt = &lease
		row.LastReviewedAt = cloneTime(&now)
		claims = append(claims, db.TodoLifecycleClaim{TodoRow: *cloneRow(row), PreviousReviewAt: previous})
	}
	return claims, nil
}

func (f *fakeLifecycleStore) GetTodo(_ context.Context, id string) (*db.TodoRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id]
	if !ok {
		return nil, db.ErrTodoNotFound
	}
	return cloneRow(row), nil
}

func (f *fakeLifecycleStore) UpdateTodoLifecycle(_ context.Context, id string, claimedReviewAt time.Time, u db.TodoLifecycleUpdate) (bool, error) {
	if f.beforeUpdate != nil {
		f.beforeUpdate()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	if row == nil || row.DoneAt != nil || row.ReviewAt == nil || !row.ReviewAt.Equal(claimedReviewAt) {
		return false, nil
	}
	row.ReviewAt = cloneTime(&u.ReviewAt)
	row.ExpiresAt = cloneTime(u.ExpiresAt)
	row.ReviewIntervalSec = u.ReviewIntervalSec
	row.LifecycleState = u.LifecycleState
	row.LastReviewedAt = cloneTime(&u.LastReviewedAt)
	row.ReviewCount++
	f.completed = append(f.completed, id)
	return true, nil
}

func (f *fakeLifecycleStore) ListTodoDecisions(_ context.Context, todoID string, all bool) ([]db.TodoDecisionRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.decisionErr != nil {
		return nil, f.decisionErr
	}
	return append([]db.TodoDecisionRow(nil), f.decisions[todoID]...), nil
}

func (f *fakeLifecycleStore) row(id string) *db.TodoRow {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneRow(f.rows[id])
}

func (f *fakeLifecycleStore) completedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.completed...)
}

func (f *fakeLifecycleStore) claimLimit() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastLimit
}

func dueAsk(id string) *db.TodoRow {
	return &db.TodoRow{ID: id, Title: id, CreatedAt: testNow.Add(-48 * time.Hour), UpdatedAt: testNow.Add(-48 * time.Hour),
		ReviewAt: timePtr(testNow.Add(-time.Minute)), LifecycleState: db.ItemLifecycleActive}
}

func dueWork(id string) *db.TodoRow {
	row := dueAsk(id)
	row.ExpiresAt = nil
	return row
}

func newTestRunner(store *fakeLifecycleStore) *Runner {
	return NewRunner(store, store, WithNow(func() time.Time { return testNow }))
}

func TestItemLifecycleDefaultsAndJitter(t *testing.T) {
	created := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	zero := func(string, string) float64 { return 0 }
	ask := ItemLifecycleDefaults(db.TodoRow{ID: "todo_ask_a", CreatedAt: created}, WithJitter(zero))
	if ask.ReviewAt == nil || !ask.ReviewAt.Equal(created.Add(24*time.Hour)) || ask.ReviewIntervalSec != 86400 {
		t.Fatalf("ask review defaults = %v, interval %d", ask.ReviewAt, ask.ReviewIntervalSec)
	}
	if ask.ExpiresAt == nil || !ask.ExpiresAt.Equal(created.Add(7*24*time.Hour)) {
		t.Fatalf("ask expiry = %v, want seven days", ask.ExpiresAt)
	}
	if ask.LifecycleState != db.ItemLifecycleActive {
		t.Fatalf("ask state = %q", ask.LifecycleState)
	}
	work := ItemLifecycleDefaults(db.TodoRow{ID: "todo_work", CreatedAt: created}, WithJitter(zero))
	if work.ReviewAt == nil || !work.ReviewAt.Equal(created.Add(24*time.Hour)) || work.ExpiresAt != nil {
		t.Fatalf("work defaults = %+v", work)
	}
	protected := ItemLifecycleDefaults(db.TodoRow{ID: "todo_ask_protected", CreatedAt: created}, WithJitter(zero), WithProtectedAsk(true))
	if protected.ExpiresAt != nil {
		t.Fatalf("irreversible/outward ask got expiry %v", protected.ExpiresAt)
	}
	policy := defaultPolicy()
	policy.AskReviewHours, policy.AskExpiryDays, policy.WorkReviewHours = 12, 3, 18
	custom := ItemLifecycleDefaults(db.TodoRow{ID: "todo_ask_custom", CreatedAt: created}, withPolicy(policy), WithJitter(zero))
	if !custom.ReviewAt.Equal(created.Add(12*time.Hour)) || !custom.ExpiresAt.Equal(created.Add(3*24*time.Hour)) {
		t.Fatalf("custom ask defaults = review %v expiry %v", custom.ReviewAt, custom.ExpiresAt)
	}

	jittered := ItemLifecycleDefaults(db.TodoRow{ID: "todo_ask_jitter", CreatedAt: created})
	if delta := jittered.ReviewAt.Sub(created.Add(24 * time.Hour)); delta < -150*time.Minute || delta > 150*time.Minute {
		t.Fatalf("review jitter delta = %v, want ±10%%", delta)
	}
	if delta := jittered.ExpiresAt.Sub(created.Add(7 * 24 * time.Hour)); delta < -17*time.Hour || delta > 17*time.Hour {
		t.Fatalf("expiry jitter delta = %v, want ±10%%", delta)
	}
}

func TestSweepRenewsAskAndDoesNotCloseExpired(t *testing.T) {
	needsRecheck := dueAsk("todo_ask_review")
	expired := dueAsk("todo_ask_expired")
	expired.ExpiresAt = timePtr(testNow.Add(-time.Hour))
	future := dueAsk("todo_ask_future")
	future.ReviewAt = timePtr(testNow.Add(time.Hour))
	future.ExpiresAt = timePtr(testNow.Add(48 * time.Hour))
	done := dueAsk("todo_ask_done")
	done.DoneAt = timePtr(testNow.Add(-time.Hour))
	store := newFakeStore(needsRecheck, expired, future, done)
	runner := newTestRunner(store)

	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.claimed != 2 || result.completed != 2 || result.needsRecheck != 1 || result.expired != 1 {
		t.Fatalf("result = %+v", result)
	}
	for _, id := range []string{needsRecheck.ID, expired.ID} {
		row := store.row(id)
		if row.DoneAt != nil || row.DoneBy != "" || row.DoneReason != "" {
			t.Fatalf("%s was closed: %+v", id, row)
		}
		if row.ReviewCount != 1 || row.LastReviewedAt == nil || !row.LastReviewedAt.Equal(testNow) {
			t.Fatalf("%s review metadata = count %d last %v", id, row.ReviewCount, row.LastReviewedAt)
		}
		if row.ReviewAt == nil || !row.ReviewAt.Equal(testNow.Add(24*time.Hour)) {
			t.Fatalf("%s next review = %v", id, row.ReviewAt)
		}
	}
	if got := store.row(needsRecheck.ID).LifecycleState; got != db.ItemLifecycleNeedsRecheck {
		t.Fatalf("review state = %q", got)
	}
	if got := store.row(expired.ID).LifecycleState; got != db.ItemLifecycleExpired {
		t.Fatalf("expired state = %q", got)
	}
	if store.row(future.ID).ReviewCount != 0 || store.row(done.ID).ReviewCount != 0 {
		t.Fatal("future or done row was reviewed")
	}

	// The renewed rows are not claimed again at the same instant.
	second, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if second.claimed != 0 || second.completed != 0 {
		t.Fatalf("same-round duplicate: %+v", second)
	}
}

func TestSweepRepairsUnclockedTodo(t *testing.T) {
	// A to-do inserted through a path that bypassed CreationDefaults (direct db.CreateTodoTx): no review clock.
	created := testNow.Add(-2 * time.Hour)
	unclocked := &db.TodoRow{ID: "todo_personal_delegate_x", Title: "delegated task",
		CreatedAt: created, UpdatedAt: created}
	store := newFakeStore(unclocked)
	runner := newTestRunner(store)

	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.claimed != 1 || result.completed != 1 || result.needsRecheck != 0 || result.expired != 0 {
		t.Fatalf("result = %+v", result)
	}
	row := store.row(unclocked.ID)
	// First-clock repair derives the review from CreatedAt with the deterministic ±10% jitter on the 24h work clock:
	// created(testNow-2h) + [21.6h,26.4h] -> [testNow+19.6h, testNow+24.4h].
	if row.ReviewAt == nil || row.ReviewAt.Before(testNow.Add(19*time.Hour)) || row.ReviewAt.After(testNow.Add(25*time.Hour)) {
		t.Fatalf("repaired review = %v, want a creation-based 24h clock near testNow+22h", row.ReviewAt)
	}
	if row.LifecycleState != db.ItemLifecycleActive || row.ReviewCount != 1 || row.LastReviewedAt == nil {
		t.Fatalf("repaired row metadata = %+v", row)
	}
	// The repaired clock is in the future, so the same sweep round does not reclaim it.
	second, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if second.claimed != 0 || second.completed != 0 {
		t.Fatalf("repaired row reclaimed: %+v", second)
	}
}

func TestSweepFirstClockRepairKeepsUnclockedAskActiveAndSetsExpiry(t *testing.T) {
	// A bypass-inserted todo_ask_* must get its ask expiry and stay Active on its first repair — not be escalated
	// to needs_recheck within a minute of creation (Orca review refinement).
	created := testNow.Add(-time.Hour)
	unclockedAsk := &db.TodoRow{ID: "todo_ask_bypassed_one", Title: "bypassed ask",
		CreatedAt: created, UpdatedAt: created}
	store := newFakeStore(unclockedAsk)
	runner := newTestRunner(store)

	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.claimed != 1 || result.completed != 1 || result.needsRecheck != 0 || result.expired != 0 {
		t.Fatalf("result = %+v", result)
	}
	row := store.row(unclockedAsk.ID)
	if row.LifecycleState != db.ItemLifecycleActive {
		t.Fatalf("first-clock ask state = %q, want active", row.LifecycleState)
	}
	if row.ReviewAt == nil || !row.ReviewAt.After(testNow) {
		t.Fatalf("ask review clock missing/past: %v", row.ReviewAt)
	}
	if row.ExpiresAt == nil {
		t.Fatal("unclocked ask did not receive its ask expiry")
	}
	// Policy default AskExpiryDays=7 with the deterministic ±10% jitter -> created + [6.3d, 7.7d].
	if row.ExpiresAt.Before(created.Add(6*24*time.Hour)) || row.ExpiresAt.After(created.Add(8*24*time.Hour)) {
		t.Fatalf("ask expiry = %v, want created+7d with jitter (created %v)", row.ExpiresAt, created)
	}
	if row.ReviewCount != 1 {
		t.Fatalf("review count = %d, want 1", row.ReviewCount)
	}
}

func TestSweepUsesPolicyIntervalAndBatchMaximum(t *testing.T) {
	rows := make([]*db.TodoRow, 25)
	for i := range rows {
		rows[i] = dueWork("todo_work_" + time.Duration(i).String())
	}
	store := newFakeStore(rows...)
	policy := defaultPolicy()
	policy.WorkReviewHours = 6
	policy.Batch = 100 // the protocol caps a round at 20
	store.hasPolicy, store.policy = true, policy
	runner := newTestRunner(store)
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.claimed != 20 || result.completed != 20 || store.claimLimit() != 20 {
		t.Fatalf("claimed=%d completed=%d limit=%d", result.claimed, result.completed, store.claimLimit())
	}
	for _, id := range store.completedIDs() {
		row := store.row(id)
		if row.ReviewIntervalSec != 6*3600 || row.ReviewAt == nil || !row.ReviewAt.Equal(testNow.Add(6*time.Hour)) {
			t.Fatalf("%s renewal = %v interval %d", id, row.ReviewAt, row.ReviewIntervalSec)
		}
	}
}

func TestSweepSkipsStandbyAndDisabledPolicy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy *policy
	}{
		{name: "disabled", policy: func() *policy { p := defaultPolicy(); p.Enabled = false; return &p }()},
		{name: "off", policy: func() *policy { p := defaultPolicy(); p.Mode = ModeOff; return &p }()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore(dueAsk("todo_ask_off"))
			store.hasPolicy, store.policy = true, *tc.policy
			runner := newTestRunner(store)
			result, err := runner.Sweep(context.Background(), testNow)
			if err != nil || !result.skipped || result.claimed != 0 || store.claimCalls != 0 {
				t.Fatalf("result=%+v err=%v claims=%d", result, err, store.claimCalls)
			}
		})
	}

	store := newFakeStore(dueAsk("todo_ask_standby"))
	runner := NewRunner(store, store, WithNow(func() time.Time { return testNow }),
		WithStandby(func(context.Context) bool { return true }))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil || !result.skipped || result.claimed != 0 || store.claimCalls != 0 {
		t.Fatalf("standby result=%+v err=%v claims=%d", result, err, store.claimCalls)
	}
}

func TestSweepDetectsManualDecisionWriteback(t *testing.T) {
	store := newFakeStore(dueAsk("todo_ask_decision"))
	store.decisions["todo_ask_decision"] = []db.TodoDecisionRow{{ID: "dec_1", TodoID: "todo_ask_decision", Source: db.DecisionManual}}
	var reconciled []string
	runner := NewRunner(store, store, WithNow(func() time.Time { return testNow }),
		WithManualDecisionReconciler(func(_ context.Context, row db.TodoDecisionRow) { reconciled = append(reconciled, row.ID) }))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.decisionBacklog != 1 || result.repairSignals != 1 || len(reconciled) != 1 || reconciled[0] != "dec_1" {
		t.Fatalf("result=%+v reconciled=%v", result, reconciled)
	}
	if store.row("todo_ask_decision").DoneAt != nil {
		t.Fatal("lifecycle closed the item itself")
	}
}

func TestSweepLostCASNeverDrivesManualDecisionRepair(t *testing.T) {
	for _, firstClock := range []bool{false, true} {
		name := "renewal"
		row := dueAsk("todo_ask_lost_cas")
		if firstClock {
			name = "first clock"
			created := testNow.Add(-time.Hour)
			row = &db.TodoRow{ID: "todo_ask_lost_cas", Title: "question", CreatedAt: created, UpdatedAt: created}
		}
		t.Run(name, func(t *testing.T) {
			store := newFakeStore(row)
			store.decisions[row.ID] = []db.TodoDecisionRow{{ID: "dec_stale", TodoID: row.ID, Source: db.DecisionManual}}
			store.beforeUpdate = func() {
				store.mu.Lock()
				current := store.rows[row.ID]
				next := testNow.Add(time.Hour)
				reopened := testNow.Add(-time.Second)
				current.ReviewAt = &next // a reopen or another writer takes over before this worker's CAS
				current.ReopenedAt = &reopened
				store.mu.Unlock()
			}
			called := 0
			runner := NewRunner(store, store, WithNow(func() time.Time { return testNow }),
				WithManualDecisionReconciler(func(context.Context, db.TodoDecisionRow) { called++ }))
			result, err := runner.Sweep(context.Background(), testNow)
			if err != nil {
				t.Fatal(err)
			}
			if result.completed != 0 || result.repairSignals != 0 || called != 0 {
				t.Fatalf("a worker that lost the CAS drove a stale repair: result=%+v calls=%d", result, called)
			}
			if store.row(row.ID).DoneAt != nil {
				t.Fatal("the lost-CAS worker closed the todo")
			}
		})
	}
}

// TestSweepWritebackOnlyDrivesManualDecisions pins the writeback contract: only Source == manual is re-driven through
// the root choke point, and among several decisions the newest in-effect manual one is the single signal. Card, agent
// and thread decisions are system/other channels and must not be relayed by this repair path.
func TestSweepWritebackOnlyDrivesManualDecisions(t *testing.T) {
	store := newFakeStore(dueAsk("todo_ask_sources"))
	store.decisions["todo_ask_sources"] = []db.TodoDecisionRow{
		{ID: "dec_agent_old", TodoID: "todo_ask_sources", Source: db.DecisionAgent},
		{ID: "dec_manual_old", TodoID: "todo_ask_sources", Source: db.DecisionManual},
		{ID: "dec_card_new", TodoID: "todo_ask_sources", Source: db.DecisionCard},
	}
	var reconciled []string
	runner := NewRunner(store, store, WithNow(func() time.Time { return testNow }),
		WithManualDecisionReconciler(func(_ context.Context, row db.TodoDecisionRow) { reconciled = append(reconciled, row.ID) }))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.decisionBacklog != 1 || result.repairSignals != 1 {
		t.Fatalf("result=%+v", result)
	}
	if len(reconciled) != 1 || reconciled[0] != "dec_manual_old" {
		t.Fatalf("reconciled=%v, want only dec_manual_old", reconciled)
	}
}

// TestSweepObserveModeDetectsButDoesNotReDrive checks the observe policy records the backlog without invoking the
// reconciler (and without a reconciler installed nothing is called either).
func TestSweepObserveModeDoesNotReDrive(t *testing.T) {
	store := newFakeStore(dueAsk("todo_ask_observe"))
	store.decisions["todo_ask_observe"] = []db.TodoDecisionRow{{ID: "dec_obs", TodoID: "todo_ask_observe", Source: db.DecisionManual}}
	store.hasPolicy, store.policy = true, func() policy { p := defaultPolicy(); p.Mode = ModeObserve; return p }()
	called := false
	runner := NewRunner(store, store, WithNow(func() time.Time { return testNow }),
		WithManualDecisionReconciler(func(context.Context, db.TodoDecisionRow) { called = true }))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.decisionBacklog != 1 || result.repairSignals != 0 || called {
		t.Fatalf("observe result=%+v called=%v", result, called)
	}
}

func TestSweepRunsExternalReconcilerAfterCAS(t *testing.T) {
	store := newFakeStore(dueAsk("todo_ask_external"))
	store.hasPolicy, store.policy = true, func() policy { p := defaultPolicy(); p.Mode, p.AutoCloseGradeA = ModeAuto, true; return p }()
	called := 0
	runner := NewRunner(store, store, WithNow(func() time.Time { return testNow }),
		WithReconciler(func(_ context.Context, row db.TodoRow, mode string, autoCloseGradeA bool) error {
			called++
			if row.ID != "todo_ask_external" || mode != ModeAuto || !autoCloseGradeA || !slices.Contains(store.completedIDs(), row.ID) {
				t.Fatalf("row=%+v mode=%q auto=%v completed=%v", row, mode, autoCloseGradeA, store.completedIDs())
			}
			return nil
		}))
	if _, err := runner.Sweep(context.Background(), testNow); err != nil {
		t.Fatal(err)
	}
	if called != 1 || store.row("todo_ask_external").DoneAt != nil {
		t.Fatalf("reconciler calls=%d, lifecycle closed=%v", called, store.row("todo_ask_external").DoneAt)
	}
	if defaultPolicy().AutoCloseGradeA {
		t.Fatal("auto_close_grade_a must default to false")
	}
}

type agedBriefFake struct{ rows []db.TodoRow }

func (f agedBriefFake) ListAgedLifecycleAskTodos(_ context.Context) ([]db.TodoRow, error) {
	return f.rows, nil
}

func TestAgedBriefLinesFormatsAndGuards(t *testing.T) {
	if got := AgedBriefLines(context.Background(), nil); got != nil {
		t.Fatalf("nil store gave %v", got)
	}
	if got := AgedBriefLines(context.Background(), "not-a-store"); got != nil {
		t.Fatalf("non-store gave %v", got)
	}
	rows := []db.TodoRow{
		{ID: "todo_ask_multiline", Title: "  first line\nsecond line  "},
		{ID: "todo_ask_long", Title: strings.Repeat("长", 120)},
	}
	got := AgedBriefLines(context.Background(), agedBriefFake{rows: rows})
	if len(got) != 2 {
		t.Fatalf("lines = %v", got)
	}
	if got[0] != "• first line second line" {
		t.Fatalf("multiline title line = %q", got[0])
	}
	longLine := strings.TrimPrefix(got[1], "• ")
	if !strings.HasSuffix(longLine, "…") || len([]rune(longLine)) != 101 {
		t.Fatalf("long title not clipped to 100 runes plus ellipsis: %d runes %q", len([]rune(longLine)), longLine)
	}
}

type fakeFreshnessReviewer struct {
	review db.TodoFreshnessReview
	err    error
	calls  int
}

func (f *fakeFreshnessReviewer) Refresh(context.Context, string, time.Time) (db.TodoFreshnessReview, error) {
	f.calls++
	return f.review, f.err
}

func TestSweepFreshnessSuppressesNeedsRecheck(t *testing.T) {
	store := newFakeStore(dueAsk("todo_ask_fresh"))
	reviewer := &fakeFreshnessReviewer{review: db.TodoFreshnessReview{KeepActive: true}}
	runner := NewRunner(store, store, WithFreshness(reviewer))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil || result.claimed != 1 || result.completed != 1 || result.needsRecheck != 0 || result.freshnessRenewed != 1 {
		t.Fatalf("result = %+v, err %v", result, err)
	}
	row := store.row("todo_ask_fresh")
	if row.LifecycleState != db.ItemLifecycleActive || row.ReviewAt == nil || !row.ReviewAt.Equal(testNow.Add(24*time.Hour)) {
		t.Fatalf("renewed row = %+v", row)
	}
	if row.DoneAt != nil || row.DoneBy != "" || row.DoneReason != "" || reviewer.calls != 1 {
		t.Fatalf("freshness closed or skipped the row: %+v, calls %d", row, reviewer.calls)
	}
}

func TestSweepFreshnessRenewalStillRunsReconcilerAfterCAS(t *testing.T) {
	store := newFakeStore(dueAsk("todo_ask_fresh_reconcile"))
	reviewer := &fakeFreshnessReviewer{review: db.TodoFreshnessReview{KeepActive: true}}
	called := 0
	runner := NewRunner(store, store, WithFreshness(reviewer), WithReconciler(func(_ context.Context, row db.TodoRow, _ string, _ bool) error {
		called++
		if row.LifecycleState != db.ItemLifecycleActive {
			t.Fatalf("reconciler row state = %q", row.LifecycleState)
		}
		return nil
	}))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil || result.completed != 1 || result.freshnessRenewed != 1 || called != 1 {
		t.Fatalf("result = %+v, reconcile calls %d, err %v", result, called, err)
	}
}

func TestSweepFreshnessReadErrorIsInconclusive(t *testing.T) {
	store := newFakeStore(dueAsk("todo_ask_inconclusive"))
	reviewer := &fakeFreshnessReviewer{err: errors.New("source timeout")}
	called := 0
	runner := NewRunner(store, store, WithFreshness(reviewer), WithReconciler(func(context.Context, db.TodoRow, string, bool) error {
		called++
		return nil
	}))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil || result.claimed != 1 || result.completed != 0 || result.needsRecheck != 0 || called != 0 {
		t.Fatalf("result = %+v, err %v", result, err)
	}
	row := store.row("todo_ask_inconclusive")
	if row.LifecycleState != db.ItemLifecycleActive || row.DoneAt != nil {
		t.Fatalf("inconclusive row escalated or closed: %+v", row)
	}
}

func TestSweepFreshnessDoesNotOverrideExpiry(t *testing.T) {
	row := dueAsk("todo_ask_expired_fresh")
	row.ExpiresAt = timePtr(testNow.Add(-time.Hour))
	store := newFakeStore(row)
	reviewer := &fakeFreshnessReviewer{review: db.TodoFreshnessReview{KeepActive: true}}
	runner := NewRunner(store, store, WithFreshness(reviewer))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil || result.expired != 1 || result.freshnessRenewed != 0 {
		t.Fatalf("result = %+v, err %v", result, err)
	}
	if got := store.row(row.ID).LifecycleState; got != db.ItemLifecycleExpired {
		t.Fatalf("state = %q", got)
	}
}

func TestRunRootLoopNoStoreSurfaceIsNoop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A store without the lifecycle surfaces must not panic or start a sweep.
	RunRootLoop(ctx, struct{}{}, func(context.Context) bool { return false }, nil, nil)
	// A real fake store with a canceled context returns from Run at once.
	store := newFakeStore(dueAsk("todo_ask_root"))
	RunRootLoop(ctx, store, func(context.Context) bool { return false },
		func(context.Context, db.TodoDecisionRow) {}, func(string, ...any) {})
	if store.claimLimit() != 0 {
		t.Fatalf("canceled root loop claimed %d rounds", store.claimLimit())
	}
}

func TestConcurrentSweepsDoNotDuplicateClaims(t *testing.T) {
	rows := make([]*db.TodoRow, 12)
	for i := range rows {
		rows[i] = dueAsk("todo_ask_concurrent_" + time.Duration(i).String())
	}
	store := newFakeStore(rows...)
	const workers = 4
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan Result, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := newTestRunner(store).Sweep(context.Background(), testNow)
			if err != nil {
				t.Errorf("sweep: %v", err)
			}
			results <- result
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	var claimed, completed int
	for result := range results {
		claimed += result.claimed
		completed += result.completed
	}
	if claimed != 12 || completed != 12 {
		t.Fatalf("claimed=%d completed=%d, want exactly 12", claimed, completed)
	}
	seen := map[string]bool{}
	for _, id := range store.completedIDs() {
		if seen[id] {
			t.Fatalf("%s completed twice", id)
		}
		seen[id] = true
	}
}

func TestSweepRejectsLeaseChangedAfterClaim(t *testing.T) {
	base := newFakeStore(dueAsk("todo_ask_stale_lease"))
	store := &staleLeaseStore{fakeLifecycleStore: base}
	runner := NewRunner(store, base, WithNow(func() time.Time { return testNow }))
	result, err := runner.Sweep(context.Background(), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if result.completed != 0 || len(base.completedIDs()) != 0 || base.row("todo_ask_stale_lease").ReviewCount != 0 {
		t.Fatalf("stale lease completed: result=%+v completed=%v", result, base.completedIDs())
	}
}

// staleLeaseStore simulates another manager claiming the row after this worker's claim but before its recheck.
type staleLeaseStore struct{ *fakeLifecycleStore }

func (s *staleLeaseStore) GetTodo(ctx context.Context, id string) (*db.TodoRow, error) {
	newer := testNow.Add(10 * time.Minute)
	s.fakeLifecycleStore.mu.Lock()
	s.fakeLifecycleStore.rows[id].ReviewAt = &newer
	s.fakeLifecycleStore.mu.Unlock()
	return s.fakeLifecycleStore.GetTodo(ctx, id)
}

func cloneRow(row *db.TodoRow) *db.TodoRow {
	if row == nil {
		return nil
	}
	cp := *row
	cp.DoneAt = cloneTime(row.DoneAt)
	cp.ReviewAt = cloneTime(row.ReviewAt)
	cp.ExpiresAt = cloneTime(row.ExpiresAt)
	cp.LastReviewedAt = cloneTime(row.LastReviewedAt)
	return &cp
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}
