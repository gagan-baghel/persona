package scheduledrun

import (
	"slices"
	"time"
)

// RetryTask is the live schedule facts that decide whether an automatic retry still owns a run.
type RetryTask struct {
	id      string
	at      time.Time
	enabled bool
	once    bool
}

// NewRetryTask projects a live scheduled task for retry cancellation.
func NewRetryTask(id string, at time.Time, enabled, once bool) RetryTask {
	return RetryTask{id: id, at: at, enabled: enabled, once: once}
}

// RetryRun is the run-history evidence used by retry cancellation.
type RetryRun struct {
	refID           string
	at              time.Time
	status          string
	sessionID       string
	deliveryUnknown bool
}

// NewRetryRun projects one schedule history row for retry cancellation.
func NewRetryRun(refID string, at time.Time, status, sessionID string, deliveryUnknown bool) RetryRun {
	return RetryRun{refID: refID, at: at, status: status, sessionID: sessionID, deliveryUnknown: deliveryUnknown}
}

// RetryCancelled is why failed's automatic retry, due at now, must not dispatch. An empty result permits the retry.
func RetryCancelled(cur RetryTask, found bool, failed RetryRun, runs []RetryRun, now time.Time) string {
	if !found {
		return "deleted"
	}
	for _, r := range slices.Backward(runs) {
		if r.refID == cur.id && r.at.After(failed.at) && r.status != "skipped" && (r.sessionID != "" || r.deliveryUnknown) {
			return "run again"
		}
	}
	if cur.once {
		if cur.enabled {
			if cur.at.After(now) {
				return "moved to " + cur.at.UTC().Format(time.RFC3339)
			}
			return "re-armed and already due"
		}
		return ""
	}
	if !cur.enabled {
		return "switched off"
	}
	return ""
}

// InitialRunMatches reports whether a history row is the original scheduled occurrence awaiting dispatch recovery.
func InitialRunMatches(taskID string, due, startedAt time.Time, refID string, runDue, runAt time.Time, manual, retried bool) bool {
	if refID != taskID || manual || retried {
		return false
	}
	if !due.IsZero() {
		return runDue.Equal(due)
	}
	return !runAt.Before(startedAt)
}

// RetryRunMatches reports whether a history row is the automatic retry represented by a durable occurrence.
func RetryRunMatches(taskID string, due, startedAt time.Time, refID string, runDue, runAt time.Time, retried, manual bool) bool {
	if refID != taskID || !retried || manual || runAt.Before(startedAt) {
		return false
	}
	return due.IsZero() || runDue.Equal(due)
}
