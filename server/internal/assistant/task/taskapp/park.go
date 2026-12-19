package taskapp

import (
	"strconv"
	"time"
)

const parkedState = "parked"

// RestoreParkAfterSideTurn restores the park ended by this stretch and stamps its original review.
// A repeated judgment still clears the side-turn check without rewriting the ledger.
func RestoreParkAfterSideTurn(state *string, until, work, now time.Time, endedAt, restoredAt *time.Time, blocked bool) (changed, absorb bool) {
	if blocked || !now.Before(until) {
		return false, false
	}
	switch *state {
	case parkedState:
		return false, endedAt.IsZero() && !restoredAt.IsZero() && !restoredAt.Before(work)
	case "", "rework":
		if endedAt.IsZero() || endedAt.Before(work) {
			return false, false
		}
		*state, *endedAt, *restoredAt = parkedState, time.Time{}, now.UTC()
		return true, true
	default:
		return false, false
	}
}

// ActiveTimeOutsideParks discounts parked intervals from the current period of inactivity.
func ActiveTimeOutsideParks(since, now time.Time, reviews int, interval func(int) (time.Time, time.Time)) time.Duration {
	active, cursor := now.Sub(since), since
	for i := 0; i < reviews; i++ {
		start, end := interval(i)
		if start.IsZero() {
			continue
		}
		if end.After(now) {
			end = now
		}
		if cursor.After(start) {
			start = cursor
		}
		if end.After(start) {
			active -= end.Sub(start)
			cursor = end
		}
	}
	return active
}

// ParkReminderReceipt accepts the next reminder or the last one admitted to the durable relay.
func ParkReminderReceipt(key, parkKey string, told bool, resends int) (int, bool) {
	if !told {
		return 0, key == parkKey
	}
	if key == parkKey+"#resend="+strconv.Itoa(resends+1) {
		return resends + 1, true
	}
	if resends > 0 {
		parkKey += "#resend=" + strconv.Itoa(resends)
	}
	if key == parkKey {
		return resends, true
	}
	return 0, false
}
