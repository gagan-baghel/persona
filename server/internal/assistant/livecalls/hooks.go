package livecalls

import "time"

// The calls going on now's test hooks (#7891): what only the root's tests take of the component, because those tests
// still run a review meeting's call through the whole Service (the urgent calls' state route on its store). Each goes
// when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root
// package"). The component's own code and tests keep its unexported names; a hook production code could name by
// accident can never be deleted.

// ReviewMost is how long after it was answered a review meeting's call is over at the latest.
const ReviewMost = liveReviewMost

// NextOver is when the earliest call is over; zero with no call.
func (l *Calls) NextOver() time.Time { return l.nextOver() }

// StopSweep stops the registry's sweep, so a test's Service hears of no call after the test ended.
func (l *Calls) StopSweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sweep != nil {
		l.sweep.Stop()
	}
}
