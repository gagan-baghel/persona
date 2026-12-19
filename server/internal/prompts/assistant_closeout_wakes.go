package prompts

// PRMergedWake is the localized event-driven closeout guidance for an unparked open supervised task
// whose delivery PR has merged with no other delivery PR remaining open (#13100).
type PRMergedWake struct {
	Language string
	PRURL    string
	OtherPRs []string
	Children []ParentCloseoutChild // completed part_of children included in a concern wake
	// Concern asks for an independent verification and an owner report through concern_report, never task completion.
	Concern bool
	// Parked: the reason the task is parked for, when it still is (its park waits on something other than these PRs).
	Parked string
}

// AllChildrenDone reports whether every attached part_of child completed without cancellation or start failure.
func (w PRMergedWake) AllChildrenDone() bool {
	for _, c := range w.Children {
		if !c.IsDone() {
			return false
		}
	}
	return true
}

// RenderPRMergedWake renders the localized PR-merge closeout wake text.
func RenderPRMergedWake(w PRMergedWake) string { return render("assistant/pr_merged_wake", w) }

const (
	ParentCloseoutOutcomeDone        = "done"
	ParentCloseoutOutcomeCancelled   = "cancelled"
	ParentCloseoutOutcomeStartFailed = "start_failed"
)

// ParentCloseoutChild summarizes one terminal part_of child to-do for a parent closeout wake.
type ParentCloseoutChild struct {
	ID      string
	Title   string
	PRs     []string
	Outcome string // "", "done", "cancelled", or "start_failed"
	Summary string // completion conclusion, cancellation reason, or start error summary
}

// IsCancelled reports whether this child ended in cancellation.
func (c ParentCloseoutChild) IsCancelled() bool { return c.Outcome == ParentCloseoutOutcomeCancelled }

// IsStartFailed reports whether this child failed to start.
func (c ParentCloseoutChild) IsStartFailed() bool {
	return c.Outcome == ParentCloseoutOutcomeStartFailed
}

// IsDone reports whether this child completed normally.
func (c ParentCloseoutChild) IsDone() bool { return !c.IsCancelled() && !c.IsStartFailed() }

// ParentCloseoutWake is the localized event-driven closeout guidance emitted when every part_of child
// of an open parent to-do (with no active Agent) has reached a terminal state (#13100).
type ParentCloseoutWake struct {
	Language string
	Personal bool
	// Concern asks for an independent verification and an owner report through concern_report, never automatic close.
	Concern   bool
	Children  []ParentCloseoutChild
	MergedPRs []string // merged direct delivery PRs of the concern itself
	Notes     string
}

// DoneCount returns how many children completed normally.
func (w ParentCloseoutWake) DoneCount() int {
	n := 0
	for _, c := range w.Children {
		if c.IsDone() {
			n++
		}
	}
	return n
}

// CancelledCount returns how many children were cancelled.
func (w ParentCloseoutWake) CancelledCount() int {
	n := 0
	for _, c := range w.Children {
		if c.IsCancelled() {
			n++
		}
	}
	return n
}

// StartFailedCount returns how many children failed to start.
func (w ParentCloseoutWake) StartFailedCount() int {
	n := 0
	for _, c := range w.Children {
		if c.IsStartFailed() {
			n++
		}
	}
	return n
}

// AllDone reports whether every child completed normally (no cancelled or start-failed child).
func (w ParentCloseoutWake) AllDone() bool {
	return w.CancelledCount() == 0 && w.StartFailedCount() == 0
}

// RenderParentCloseoutWake renders the localized parent closeout wake text.
func RenderParentCloseoutWake(w ParentCloseoutWake) string {
	return render("assistant/parent_closeout_wake", w)
}

// CoveredByDoneWake is the look-back guidance emitted when the task covering another task reaches a
// terminal state (#31238).
type CoveredByDoneWake struct {
	Language    string
	SourceID    string
	SourceTitle string
	TargetID    string
	TargetTitle string
	Outcome     string // done, cancelled or start_failed
}

// RenderCoveredByDoneWake renders the covered-by look-back wake text.
func RenderCoveredByDoneWake(w CoveredByDoneWake) string {
	return render("assistant/covered_by_done", w)
}

// CoveredByHealthWake is the de-duplicated health revisit emitted when the task carrying other
// tasks' work stays non-terminal without progress past the conservative bound (#31238 follow-up).
type CoveredByHealthWake struct {
	Language    string
	SourceID    string
	SourceTitle string
	TargetID    string
	TargetTitle string
	Reason      string // long_park or no_progress
	Hours       int
}

// RenderCoveredByHealthWake renders the covered-by health revisit text.
func RenderCoveredByHealthWake(w CoveredByHealthWake) string {
	return render("assistant/covered_by_health", w)
}
