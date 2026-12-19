// coveredby_parkchain.go: anchor a health episode at the start of the unbroken
// parked stretch, not at the newest re-park review.
package watchstall

import "time"

// ParkStep is one review's minimal park-chain fact. Its fields stay unexported
// with a constructor/accessors so the library component adds no exported-field
// record to the domain ratchet (same shape as Plan).
type ParkStep struct {
	at     time.Time
	parked bool
}

// NewParkStep builds one chain step.
func NewParkStep(at time.Time, parked bool) ParkStep {
	return ParkStep{at: at, parked: parked}
}

// At is the review instant.
func (p ParkStep) At() time.Time { return p.at }

// Parked reports whether the review verdict was parked.
func (p ParkStep) Parked() bool { return p.parked }

// ContinuousParkStart walks the review ledger backwards from the newest review
// and returns the At of the oldest review in the unbroken trailing run whose
// verdict is parked. A non-parked review (a decision, rework, needs_user or a
// fresh pending/working state) breaks the run; a latest review that is not
// parked yields the zero time.
//
// Re-parks do not break the run: the incident target was automatically re-parked
// every few minutes while waiting on the same external event, so anchoring at
// the newest review reset the 4h health clock indefinitely. The oldest parked
// review names the real start of the stagnation stretch.
func ContinuousParkStart(steps []ParkStep) time.Time {
	var start time.Time
	for i := len(steps) - 1; i >= 0; i-- {
		if !steps[i].parked {
			break
		}
		start = steps[i].at
	}
	return start
}
