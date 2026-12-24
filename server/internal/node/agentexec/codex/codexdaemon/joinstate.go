package codexdaemon

import "time"

// JoinDue reports whether a pane's background join may run at now. While busy
// it never is; an explicit next attempt time wins, otherwise the first failed
// attempt's elapsed backoff decides. A zero failure time means the pane is
// due immediately.
func JoinDue(busy bool, nextAt, failedAt time.Time, now time.Time, retryInterval time.Duration) bool {
	if busy {
		return false
	}
	if !nextAt.IsZero() {
		return !now.Before(nextAt)
	}
	return failedAt.IsZero() || now.Sub(failedAt) >= retryInterval
}
