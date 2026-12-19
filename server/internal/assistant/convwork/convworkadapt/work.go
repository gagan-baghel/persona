package convworkadapt

import (
	"github.com/nwverse/persona/server/internal/assistant/convwork"
	"github.com/nwverse/persona/server/internal/proto"
)

// Work reads convwork totals through the core visitor and writes them onto the session's existing work object. Its
// fields stay unexported; the application passes it to Totals.Accept and then asks for the wire state.
type Work struct {
	running    int
	needsYou   int
	failed     int
	doneRecent int
}

// VisitRunning records the running count.
func (w *Work) VisitRunning(c convwork.Count) { w.running = c.Wire() }

// VisitNeedsYou records the needs-you count.
func (w *Work) VisitNeedsYou(c convwork.Count) { w.needsYou = c.Wire() }

// VisitFailed records the failed count.
func (w *Work) VisitFailed(c convwork.Count) { w.failed = c.Wire() }

// VisitDoneRecent records the recently finished count.
func (w *Work) VisitDoneRecent(c convwork.Count) { w.doneRecent = c.Wire() }

// Counts returns the four counts as a wire work state. The application merges them into any existing triage state;
// keeping the merge there lets this adapter only convert domain values to the contract.
func (w *Work) Counts() proto.WorkState {
	return proto.WorkState{Running: w.running, NeedsYou: w.needsYou, Failed: w.failed, DoneRecent: w.doneRecent}
}
