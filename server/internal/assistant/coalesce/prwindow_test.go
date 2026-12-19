package coalesce_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/coalesce"
)

var prBase = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

const prTestURL = "https://github.com/example/repo/pull/42"

func prKey() coalesce.PRKey {
	return coalesce.NewPRKey("todo-1", prTestURL)
}

func obs(class coalesce.PRClass, source coalesce.PRSource, at time.Time) coalesce.PRObservation {
	return coalesce.NewPRObservation(prKey(), "abc123", class, source, at)
}

// TestPRWindowCrossSourceDuplicateCollapses reproduces the reported back-to-back pair: the PR-status
// router announces an event and the Inbox parked fallback observes the same PR head seconds later. Only
// the first is emitted.
func TestPRWindowCrossSourceDuplicateCollapses(t *testing.T) {
	w := &coalesce.PRWindow{}

	first := obs(coalesce.PRClassCI, coalesce.PRSourceStatus, prBase)
	if got := w.Decide(first); got != coalesce.VerdictEmit {
		t.Fatalf("first PR-route observation = %v, want emit", got)
	}
	echo := obs(coalesce.PRClassCI, coalesce.PRSourceInbox, prBase.Add(5*time.Second))
	if got := w.Decide(echo); got != coalesce.VerdictDuplicate {
		t.Fatalf("inbox echo = %v, want duplicate", got)
	}

	// The reverse order must collapse too: inbox first, PR route second.
	w.Reset()
	if got := w.Decide(obs(coalesce.PRClassConflict, coalesce.PRSourceInbox, prBase)); got != coalesce.VerdictEmit {
		t.Fatalf("first inbox observation = %v, want emit", got)
	}
	if got := w.Decide(obs(coalesce.PRClassConflict, coalesce.PRSourceStatus, prBase.Add(3*time.Second))); got != coalesce.VerdictDuplicate {
		t.Fatalf("PR-route echo = %v, want duplicate", got)
	}
}

// TestPRWindowCrossSourceDuplicateExpiresAfterWindow ensures a later genuine observation is not
// permanently silenced.
func TestPRWindowCrossSourceDuplicateExpiresAfterWindow(t *testing.T) {
	w := &coalesce.PRWindow{}
	if got := w.Decide(obs(coalesce.PRClassCI, coalesce.PRSourceStatus, prBase)); got != coalesce.VerdictEmit {
		t.Fatalf("first = %v", got)
	}
	later := obs(coalesce.PRClassCI, coalesce.PRSourceInbox, prBase.Add(coalesce.PRDedupWindow+time.Second))
	if got := w.Decide(later); got != coalesce.VerdictEmit {
		t.Fatalf("echo after dedup window = %v, want emit", got)
	}
}

// TestPRWindowParkedChurnCoalesces verifies rapid non-terminal repeats on a parked scope collapse onto
// the leading emission.
func TestPRWindowParkedChurnCoalesces(t *testing.T) {
	w := &coalesce.PRWindow{}
	first := obs(coalesce.PRClassStatus, coalesce.PRSourceStatus, prBase).WithParked(true)
	if got := w.Decide(first); got != coalesce.VerdictEmit {
		t.Fatalf("first churn = %v, want emit", got)
	}
	for i, d := range []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second} {
		repeat := obs(coalesce.PRClassStatus, coalesce.PRSourceStatus, prBase.Add(d)).
			WithParked(true).WithEventID(fmt.Sprintf("status-%d", i)) // distinct coarse churn identity
		if got := w.Decide(repeat); got != coalesce.VerdictCoalesced {
			t.Fatalf("churn repeat %d at %v = %v, want coalesced", i, d, got)
		}
	}
	// After the debounce window the next observation emits again.
	after := obs(coalesce.PRClassStatus, coalesce.PRSourceStatus, prBase.Add(coalesce.PRChurnWindow+time.Second)).
		WithParked(true)
	if got := w.Decide(after); got != coalesce.VerdictEmit {
		t.Fatalf("churn after window = %v, want emit", got)
	}
}

// TestPRWindowUnparkedChurnNotDebounced ensures the parked-only debounce does not alter active tasks.
func TestPRWindowUnparkedChurnNotDebounced(t *testing.T) {
	w := &coalesce.PRWindow{}
	for i := 0; i < 3; i++ {
		o := obs(coalesce.PRClassStatus, coalesce.PRSourceStatus, prBase.Add(time.Duration(i)*time.Second)).
			WithEventID(fmt.Sprintf("s-%d", i))
		if got := w.Decide(o); got != coalesce.VerdictEmit {
			t.Fatalf("unparked churn %d = %v, want emit", i, got)
		}
	}
}

// TestPRWindowUrgentClassesAlwaysPassImmediately is the safety contract: terminal, conflict and
// actionable review transitions are never debounced. A fresh urgent observation emits even when it
// follows another urgent observation inside the churn horizon (distinct identity/state).
func TestPRWindowUrgentClassesAlwaysPassImmediately(t *testing.T) {
	for _, class := range []coalesce.PRClass{
		coalesce.PRClassTerminal,
		coalesce.PRClassConflict,
		coalesce.PRClassReview,
	} {
		t.Run(class.String(), func(t *testing.T) {
			w := &coalesce.PRWindow{}
			first := obs(class, coalesce.PRSourceStatus, prBase).WithParked(true).WithEventID("first")
			if got := w.Decide(first); got != coalesce.VerdictEmit {
				t.Fatalf("first %s = %v", class, got)
			}
			// A genuinely new urgent transition (new fine identity) seconds later must pass at once.
			next := obs(class, coalesce.PRSourceStatus, prBase.Add(2*time.Second)).
				WithParked(true).WithEventID("second")
			if got := w.Decide(next); got != coalesce.VerdictEmit {
				t.Fatalf("new %s transition = %v, want emit", class, got)
			}
		})
	}
}

// TestPRWindowNewHeadResets verifies a new commit is a new stream: an old-head echo must not suppress the
// new head's event, and churn state resets.
func TestPRWindowNewHeadResets(t *testing.T) {
	w := &coalesce.PRWindow{}
	old := obs(coalesce.PRClassStatus, coalesce.PRSourceStatus, prBase).WithParked(true)
	if got := w.Decide(old); got != coalesce.VerdictEmit {
		t.Fatalf("old head = %v", got)
	}
	newHead := coalesce.NewPRObservation(prKey(), "new-head", coalesce.PRClassStatus, coalesce.PRSourceStatus, prBase.Add(time.Second)).
		WithParked(true)
	if got := w.Decide(newHead); got != coalesce.VerdictEmit {
		t.Fatalf("new head churn = %v, want emit", got)
	}
	// And a conflict on the new head passes despite a prior conflict claim on the old head.
	conflict := coalesce.NewPRObservation(prKey(), "new-head", coalesce.PRClassConflict, coalesce.PRSourceInbox, prBase.Add(2*time.Second))
	if got := w.Decide(conflict); got != coalesce.VerdictEmit {
		t.Fatalf("conflict on new head = %v, want emit", got)
	}
}

// TestPRWindowSameIdentityRepeat dedups a same-channel repeat carrying the same event identity.
func TestPRWindowSameIdentityRepeat(t *testing.T) {
	w := &coalesce.PRWindow{}
	o := obs(coalesce.PRClassReview, coalesce.PRSourceStatus, prBase).WithEventID("review:99")
	if got := w.Decide(o); got != coalesce.VerdictEmit {
		t.Fatalf("first = %v", got)
	}
	again := obs(coalesce.PRClassReview, coalesce.PRSourceStatus, prBase.Add(time.Second)).WithEventID("review:99")
	if got := w.Decide(again); got != coalesce.VerdictDuplicate {
		t.Fatalf("same review identity = %v, want duplicate", got)
	}
}

// TestPRWindowDistinctReviewIdentityPasses ensures two different reviews on one head are both delivered.
func TestPRWindowDistinctReviewIdentityPasses(t *testing.T) {
	w := &coalesce.PRWindow{}
	for _, id := range []string{"review:1", "review:2"} {
		o := obs(coalesce.PRClassReview, coalesce.PRSourceStatus, prBase.Add(time.Second)).WithEventID(id)
		if got := w.Decide(o); got != coalesce.VerdictEmit {
			t.Fatalf("review %s = %v, want emit", id, got)
		}
	}
}

// TestPRWindowUnkeyedAlwaysEmits ensures a missing correlation key never suppresses an event.
func TestPRWindowUnkeyedAlwaysEmits(t *testing.T) {
	w := &coalesce.PRWindow{}
	o := coalesce.NewPRObservation(coalesce.NewPRKey("", ""), "", coalesce.PRClassConflict, coalesce.PRSourceStatus, prBase)
	for i := 0; i < 5; i++ {
		if got := w.Decide(o); got != coalesce.VerdictEmit {
			t.Fatalf("unkeyed observation %d = %v, want emit", i, got)
		}
	}
}

// TestPRWindowBoundedAndEvicted verifies the map cannot grow without bound and stale scopes are dropped.
func TestPRWindowBoundedAndEvicted(t *testing.T) {
	w := &coalesce.PRWindow{}
	// Many distinct scopes: the cap evicts the oldest rather than growing forever.
	for i := 0; i < 5000; i++ {
		key := coalesce.NewPRKey(fmt.Sprintf("todo-%d", i), prTestURL)
		o := coalesce.NewPRObservation(key, "abc123", coalesce.PRClassStatus, coalesce.PRSourceStatus, prBase.Add(time.Duration(i)*time.Millisecond))
		w.Decide(o)
	}
	if n := w.Len(); n > 4096 {
		t.Fatalf("scope map grew to %d, above cap 4096", n)
	}

	// A scope idle longer than the dedup window starts fresh instead of carrying old claims.
	w.Reset()
	k := prKey()
	first := obs(coalesce.PRClassCI, coalesce.PRSourceStatus, prBase)
	w.Decide(first)
	old := coalesce.NewPRObservation(k, "abc", coalesce.PRClassCI, coalesce.PRSourceInbox, prBase.Add(coalesce.PRDedupWindow+time.Minute))
	if got := w.Decide(old); got != coalesce.VerdictEmit {
		t.Fatalf("stale scope echo = %v, want emit after TTL", got)
	}
}

// TestPRWindowConcurrent is the -race concurrency contract: many goroutines sharing one window must not
// race and must keep the map bounded.
func TestPRWindowConcurrent(t *testing.T) {
	w := &coalesce.PRWindow{}
	const goroutines = 32
	const perG = 200
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perG; i++ {
				source := coalesce.PRSourceStatus
				if g%2 == 0 {
					source = coalesce.PRSourceInbox
				}
				// Spread across a handful of scopes to exercise locking and eviction.
				key := coalesce.NewPRKey(fmt.Sprintf("todo-%d", g%8), prTestURL)
				o := coalesce.NewPRObservation(key, "abc123", coalesce.PRClassStatus, source, prBase.Add(time.Duration(i)*time.Millisecond)).
					WithParked(true).WithEventID(fmt.Sprintf("e-%d", i))
				_ = w.Decide(o)
			}
		}(g)
	}
	wg.Wait()
	if n := w.Len(); n > 4096 {
		t.Fatalf("concurrent scope map = %d, above cap", n)
	}
}

// TestPRWindowCrossSourceClassMismatchCollapses models the real wiring: the PR router classifies an event as CI
// while the coarse Inbox fallback only knows a generic non-urgent PR observation. The echo still collapses.
func TestPRWindowCrossSourceClassMismatchCollapses(t *testing.T) {
	w := &coalesce.PRWindow{}
	if got := w.Decide(obs(coalesce.PRClassCI, coalesce.PRSourceStatus, prBase)); got != coalesce.VerdictEmit {
		t.Fatalf("PR CI = %v", got)
	}
	coarse := obs(coalesce.PRClassStatus, coalesce.PRSourceInbox, prBase.Add(4*time.Second))
	if got := w.Decide(coarse); got != coalesce.VerdictDuplicate {
		t.Fatalf("coarse inbox echo across classes = %v, want duplicate", got)
	}
}

// TestPRWindowUrgentIncomingNotSwallowedByOtherClassClaim guarantees a fresh urgent transition is never collapsed
// by an earlier non-urgent claim from the other channel on the same head.
func TestPRWindowUrgentIncomingNotSwallowedByOtherClassClaim(t *testing.T) {
	for _, urgent := range []coalesce.PRClass{coalesce.PRClassConflict, coalesce.PRClassTerminal, coalesce.PRClassReview} {
		w := &coalesce.PRWindow{}
		if got := w.Decide(obs(coalesce.PRClassCI, coalesce.PRSourceInbox, prBase)); got != coalesce.VerdictEmit {
			t.Fatalf("prior CI claim = %v", got)
		}
		fresh := obs(urgent, coalesce.PRSourceStatus, prBase.Add(2*time.Second)).WithEventID("urgent-new")
		if got := w.Decide(fresh); got != coalesce.VerdictEmit {
			t.Fatalf("fresh %s after CI claim = %v, want emit", urgent, got)
		}
	}
}

func TestPRClassImmediate(t *testing.T) {
	for _, c := range []coalesce.PRClass{coalesce.PRClassTerminal, coalesce.PRClassConflict, coalesce.PRClassReview} {
		if !c.Immediate() {
			t.Errorf("%s should be immediate", c)
		}
	}
	for _, c := range []coalesce.PRClass{coalesce.PRClassCI, coalesce.PRClassFeedback, coalesce.PRClassStatus} {
		if c.Immediate() {
			t.Errorf("%s should not be immediate", c)
		}
	}
	if !coalesce.PRClassStatus.Churnable() || !coalesce.PRClassCI.Churnable() {
		t.Errorf("status and CI should be churn-debounceable")
	}
	for _, c := range []coalesce.PRClass{coalesce.PRClassFeedback, coalesce.PRClassTerminal, coalesce.PRClassConflict, coalesce.PRClassReview} {
		if c.Churnable() {
			t.Errorf("%s should not be churn-debounced (identity/urgency must pass)", c)
		}
	}
}

// TestPRWindowDistinctFeedbackPassesWhenParkedRapidly is the "new review comments are never suppressed"
// contract: distinct comment identities within the churn horizon on a parked scope all emit.
func TestPRWindowDistinctFeedbackPassesWhenParkedRapidly(t *testing.T) {
	w := &coalesce.PRWindow{}
	for i, id := range []string{"comment:1", "comment:2", "comment:3"} {
		o := obs(coalesce.PRClassFeedback, coalesce.PRSourceStatus, prBase.Add(time.Duration(i)*2*time.Second)).
			WithParked(true).WithEventID(id)
		if got := w.Decide(o); got != coalesce.VerdictEmit {
			t.Fatalf("new feedback %s = %v, want emit", id, got)
		}
	}
}

// TestPRWindowCrossSourceFeedbackEchoStillCollapses confirms the other channel's copy of the same coarse
// feedback event is still deduplicated even though distinct comments pass.
func TestPRWindowCrossSourceFeedbackEchoStillCollapses(t *testing.T) {
	w := &coalesce.PRWindow{}
	first := obs(coalesce.PRClassFeedback, coalesce.PRSourceStatus, prBase).WithEventID("comment:7")
	if got := w.Decide(first); got != coalesce.VerdictEmit {
		t.Fatalf("first = %v", got)
	}
	echo := obs(coalesce.PRClassFeedback, coalesce.PRSourceInbox, prBase.Add(4*time.Second))
	if got := w.Decide(echo); got != coalesce.VerdictDuplicate {
		t.Fatalf("cross-source feedback echo = %v, want duplicate", got)
	}
}

// TestPRWindowFailedDeliveryDoesNotPoisonRetry is the regression for the pre-fix ordering: the Inbox path used to
// Decide (record) before the supervisor relay, so a failed fallback left a churn claim that coalesced the retry
// within 30s and silently dropped the event. Peek must not record; only Commit after success does.
func TestPRWindowFailedDeliveryDoesNotPoisonRetry(t *testing.T) {
	w := &coalesce.PRWindow{}
	mk := func(at time.Time) coalesce.PRObservation {
		return obs(coalesce.PRClassCI, coalesce.PRSourceInbox, at).WithParked(true)
	}

	// First attempt: the read-only check emits, the relay fails, and the caller never commits.
	if got := w.Peek(mk(prBase)); got != coalesce.VerdictEmit {
		t.Fatalf("first peek = %v, want emit", got)
	}
	if n := w.Len(); n != 0 {
		t.Fatalf("Peek mutated the window: Len=%d, want 0", n)
	}

	// Retry inside the 30s churn window must still emit: the failed attempt wrote nothing.
	retryAt := prBase.Add(10 * time.Second)
	if got := w.Peek(mk(retryAt)); got != coalesce.VerdictEmit {
		t.Fatalf("retry after failed delivery = %v, want emit", got)
	}

	// The retry is delivered and only then committed.
	w.Commit(mk(retryAt))

	// A further repeat inside the window now collapses onto the successful emission.
	if got := w.Peek(mk(prBase.Add(20 * time.Second))); got != coalesce.VerdictCoalesced {
		t.Fatalf("repeat after commit = %v, want coalesced", got)
	}

	// Past the churn window (measured from the successful commit) a genuine repeat emits again. Peek is
	// read-only, so the earlier coalesced peek did not move the marker.
	if got := w.Peek(mk(retryAt.Add(coalesce.PRChurnWindow + time.Second))); got != coalesce.VerdictEmit {
		t.Fatalf("repeat after churn window = %v, want emit", got)
	}
}

// TestPRWindowPeekSeesCommittedCrossSourceClaim ensures Peek honours a claim the other channel already committed
// while itself recording nothing.
func TestPRWindowPeekSeesCommittedCrossSourceClaim(t *testing.T) {
	w := &coalesce.PRWindow{}
	if got := w.Decide(obs(coalesce.PRClassCI, coalesce.PRSourceStatus, prBase)); got != coalesce.VerdictEmit {
		t.Fatalf("status route = %v, want emit", got)
	}
	inbox := obs(coalesce.PRClassCI, coalesce.PRSourceInbox, prBase.Add(2*time.Second)).WithParked(true)
	if got := w.Peek(inbox); got != coalesce.VerdictDuplicate {
		t.Fatalf("inbox peek = %v, want duplicate", got)
	}
}

// TestPRWindowPeekCommitConcurrent runs the check/commit split under -race to catch lock or ring corruption.
func TestPRWindowPeekCommitConcurrent(t *testing.T) {
	w := &coalesce.PRWindow{}
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			at := prBase.Add(time.Duration(g) * time.Millisecond)
			o := obs(coalesce.PRClassStatus, coalesce.PRSourceInbox, at).WithParked(true)
			if w.Peek(o) == coalesce.VerdictEmit {
				w.Commit(o)
			}
		}(g)
	}
	wg.Wait()
}

// TestClassifyInboxPR locks the neutral fact-to-class mapping the Inbox adapter relies on, including precedence.
func TestClassifyInboxPR(t *testing.T) {
	cases := []struct {
		name          string
		state, review string
		checks        string
		conflicts     bool
		want          coalesce.PRClass
	}{
		{name: "merged", state: "merged", want: coalesce.PRClassTerminal},
		{name: "closed", state: "closed", want: coalesce.PRClassTerminal},
		{name: "conflict", conflicts: true, want: coalesce.PRClassConflict},
		{name: "changes requested", review: "changes_requested", want: coalesce.PRClassReview},
		{name: "failed checks", checks: "failure", want: coalesce.PRClassCI},
		{name: "plain feedback", want: coalesce.PRClassFeedback},
		// Terminal and conflict outrank the weaker signals.
		{name: "merged with failed checks", state: "merged", checks: "failure", want: coalesce.PRClassTerminal},
		{name: "conflict over failed checks", conflicts: true, checks: "failure", want: coalesce.PRClassConflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := coalesce.ClassifyInboxPR(tc.state, tc.review, tc.checks, tc.conflicts); got != tc.want {
				t.Fatalf("ClassifyInboxPR = %v, want %v", got, tc.want)
			}
		})
	}
}
