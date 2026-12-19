package projection

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A failed start its supervisor cancelled before #5322 still has its start_error, no done_by and the ledger's
// cancellation: it reads Cancelled with the review's reason, never as a failed start waiting for a retry, however old
// (#24264). A cancellation from before the failure belongs to an earlier round of a reopened task and is not read.
func TestCancelledFailedStartReadsCancelled(t *testing.T) {
	failedAt := time.Date(2026, 11, 9, 15, 10, 58, 0, time.UTC)
	now := failedAt.Add(27 * 24 * time.Hour)
	note := "the directory does not exist there; dispatched again as todo_replacement"
	failed := func(reviews ...Review) Facts {
		return Facts{
			ID: "todo_failed", Title: "Deploy the panel", Origin: "conv_main", PlanID: "plan_1",
			CreatedAt: failedAt.Add(-7 * time.Second), UpdatedAt: failedAt, DoneAt: &failedAt,
			StartError: "directory <path> does not exist",
			Supervision: &Supervision{Supervisor: "conv_main", State: reviewCancelled, Reviews: reviews,
				UpdatedAt: failedAt.Add(2 * time.Minute)},
		}
	}
	cancelAfter := Review{At: failedAt.Add(2 * time.Minute), Verdict: reviewCancelled, Note: note + "\nmore detail"}
	cancelBefore := Review{At: failedAt.Add(-time.Hour), Verdict: reviewCancelled, Note: "an earlier round"}

	for _, tc := range []struct {
		name   string
		facts  Facts
		reason assistantwire.TodoReason
		closed bool
	}{
		{"cancelled after the failure", failed(cancelAfter), assistantwire.TodoReasonCanceled, true},
		{"cancelled in an earlier round", failed(cancelBefore), assistantwire.TodoReasonRest, false},
		{"ledger cancelled, last review another verdict", failed(cancelAfter, Review{At: failedAt.Add(time.Hour),
			Verdict: reviewAccepted}), assistantwire.TodoReasonRest, false},
		{"ledger cancelled with no review", failed(), assistantwire.TodoReasonRest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.facts
			if got := f.closed(); got != tc.closed {
				t.Fatalf("closed() = %v, want %v", got, tc.closed)
			}
			v := View(f, now)
			if v.Reason != tc.reason {
				t.Fatalf("view = %+v, want reason %s", v, tc.reason)
			}
			if !tc.closed {
				return
			}
			if v.Phase != assistantwire.TodoPhaseDone || v.Section != assistantwire.TodoListSectionDone || len(v.Asks) > 0 {
				t.Fatalf("cancelled failed start = %+v, want done/done with no retry", v)
			}
			if v.Line == nil || v.Line.Key != string(assistantwire.TodoLineKeyCanceled) || v.Line.Args["reason"] != note {
				t.Fatalf("line = %+v, want canceled with the review's first line", v.Line)
			}
		})
	}

	t.Run("cancellation wins over a covering to-do", func(t *testing.T) {
		f := failed(cancelAfter)
		f.Superseded, f.SupersededBy = true, "todo_replacement"
		if v := View(f, now); v.Reason != assistantwire.TodoReasonCanceled {
			t.Fatalf("superseded and cancelled = %+v, want canceled", v)
		}
	})

	t.Run("canonical start_failed", func(t *testing.T) {
		f := failed(cancelAfter)
		f.Canonical = &assistantwire.TodoDisplayState{Section: "needs_you", Lifecycle: "open", ExecutionState: "start_failed"}
		if !f.closed() {
			t.Fatal("canonical cancelled failed start is not closed")
		}
		var got assistantwire.TodoSummary
		var section string
		VisitRows([]Facts{f}, now, func(_ int, v assistantwire.TodoSummary, _ *assistantwire.TodoWait, s string, _ assistantwire.TodoBlockerID) {
			got, section = v, s
		})
		if got.Phase != assistantwire.TodoPhaseDone || got.Reason != assistantwire.TodoReasonCanceled || section != "cancelled" ||
			len(got.Asks) > 0 || got.Line == nil || got.Line.Args["reason"] != note {
			t.Fatalf("canonical = %s/%+v, want cancelled done/canceled with the review's reason and no retry", section, got)
		}
		f.Supervision.Reviews = []Review{cancelBefore}
		if f.closed() {
			t.Fatal("canonical failed start with an earlier round's cancellation reads closed")
		}
	})
}

func TestCancelledFailedStartRule(t *testing.T) {
	failedAt := time.Date(2026, 11, 9, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		startError string
		doneBy     string
		doneAt     *time.Time
		verdict    string
		at         time.Time
		want       bool
	}{
		{"cancelled after", "no such directory", "", &failedAt, reviewCancelled, failedAt.Add(time.Minute), true},
		{"cancelled at the same moment", "no such directory", "", &failedAt, reviewCancelled, failedAt, true},
		{"cancelled before", "no such directory", "", &failedAt, reviewCancelled, failedAt.Add(-time.Second), false},
		{"accepted", "no such directory", "", &failedAt, reviewAccepted, failedAt.Add(time.Minute), false},
		{"no start error", "", "", &failedAt, reviewCancelled, failedAt.Add(time.Minute), false},
		{"closed by someone", "no such directory", doneByReview, &failedAt, reviewCancelled, failedAt.Add(time.Minute), false},
		{"no failure time", "no such directory", "", nil, reviewCancelled, failedAt, false},
	} {
		if got := CancelledFailedStart(tc.startError, tc.doneBy, tc.doneAt, tc.verdict, tc.at); got != tc.want {
			t.Errorf("%s: CancelledFailedStart = %v, want %v", tc.name, got, tc.want)
		}
	}
}
