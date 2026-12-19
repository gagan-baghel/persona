package scheduledrun

import (
	"testing"
	"time"
)

func TestRetryCancelledWhenOwnerActed(t *testing.T) {
	failedAt := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
	retryAt := failedAt.Add(3 * time.Minute)
	failed := NewRetryRun("fu", failedAt, "failed", "", false)
	oneOff := NewRetryTask("fu", failedAt, false, true)
	at := func(when time.Time) RetryTask { return NewRetryTask("fu", when, true, true) }
	ran := func(r RetryRun) []RetryRun { return []RetryRun{failed, r} }
	cases := []struct {
		name   string
		cur    RetryTask
		found  bool
		runs   []RetryRun
		cancel bool
	}{
		{"untouched", oneOff, true, []RetryRun{failed}, false},
		{"run now", oneOff, true, ran(NewRetryRun("fu", failedAt.Add(time.Minute), "ok", "s1", false)), true},
		{"later failed send", oneOff, true, ran(NewRetryRun("fu", failedAt.Add(time.Minute), "failed", "s1", false)), true},
		{"not started", oneOff, true, ran(NewRetryRun("fu", failedAt.Add(time.Minute), "failed", "", false)), false},
		{"lost receipt", oneOff, true, ran(NewRetryRun("fu", failedAt.Add(time.Minute), "failed", "", true)), true},
		{"skipped", oneOff, true, ran(NewRetryRun("fu", failedAt.Add(time.Minute), "skipped", "s1", false)), false},
		{"another task", oneOff, true, ran(NewRetryRun("other", failedAt.Add(time.Minute), "ok", "s2", false)), false},
		{"older run", oneOff, true, []RetryRun{NewRetryRun("fu", failedAt.Add(-time.Hour), "ok", "s0", false), failed}, false},
		{"moved later", at(failedAt.Add(time.Hour)), true, []RetryRun{failed}, true},
		{"re-armed already due", at(retryAt.Add(-time.Minute)), true, []RetryRun{failed}, true},
		{"re-armed at retry deadline", at(retryAt), true, []RetryRun{failed}, true},
		{"deleted", RetryTask{}, false, []RetryRun{failed}, true},
		{"repeating", NewRetryTask("fu", failedAt.Add(time.Hour), true, false), true, []RetryRun{failed}, false},
		{"repeating disabled", NewRetryTask("fu", failedAt.Add(time.Hour), false, false), true, []RetryRun{failed}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			why := RetryCancelled(tc.cur, tc.found, failed, tc.runs, retryAt)
			if (why != "") != tc.cancel {
				t.Fatalf("cancel %v, got %q", tc.cancel, why)
			}
		})
	}
}

func TestRetryRunMatchesDurableOccurrence(t *testing.T) {
	now := time.Now().UTC()
	due := now.Add(-time.Minute)
	for _, tc := range []struct {
		name    string
		refID   string
		runDue  time.Time
		runAt   time.Time
		retried bool
		manual  bool
		want    bool
	}{
		{name: "exact", refID: "task", runDue: due, runAt: now, retried: true, want: true},
		{name: "wrong task", refID: "other", runDue: due, runAt: now, retried: true},
		{name: "not retry", refID: "task", runDue: due, runAt: now},
		{name: "manual", refID: "task", runDue: due, runAt: now, retried: true, manual: true},
		{name: "before claim", refID: "task", runDue: due, runAt: now.Add(-time.Second), retried: true},
		{name: "other occurrence", refID: "task", runDue: due.Add(-time.Hour), runAt: now, retried: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RetryRunMatches("task", due, now, tc.refID, tc.runDue, tc.runAt, tc.retried, tc.manual); got != tc.want {
				t.Fatalf("RetryRunMatches = %v, want %v", got, tc.want)
			}
		})
	}
	if !RetryRunMatches("task", time.Time{}, now, "task", time.Time{}, now, true, false) {
		t.Fatal("a legacy zero due must match by start time")
	}
}
