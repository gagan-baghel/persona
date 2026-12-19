package report_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/report"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

// someSummary is a valid summary.
func someSummary(t *testing.T) report.Summary {
	t.Helper()
	return domaintest.Ok(t, report.ParseSummary("summary 1"))
}

// raises fails the test unless do raises the defect want ("<op>: <cause>").
func raises(t *testing.T, want string, do func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if d, ok := r.(defect.Defect); !ok || d.Error() != want {
			t.Errorf("raised %v, want the defect %q", r, want)
		}
	}()
	do()
}

func TestParseSummaryNeverMakesTheZeroSummary(t *testing.T) {
	var zero report.Summary
	if someSummary(t) == zero {
		t.Error("ParseSummary made the zero Summary")
	}
}

func TestParseSummaryRefusesInvalidInput(t *testing.T) {
	got := domaintest.Fails(t, report.ParseSummary(" "))
	if want := "invalid report.summary.empty summary"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheZeroKindIsADefect(t *testing.T) {
	var zero report.Kind
	raises(t, "report.Kind.Accept: the zero Kind", func() { zero.Accept(nil) })
}

// kindNames is the test's own visitor: it keeps the name of each kind it is told.
type kindNames struct{ names []string }

func (r *kindNames) VisitWaitingOnYou() { r.names = append(r.names, "waiting_on_you") }
func (r *kindNames) VisitWorking()      { r.names = append(r.names, "working") }
func (r *kindNames) VisitAnswered()     { r.names = append(r.names, "answered") }
func (r *kindNames) VisitNoAnswer()     { r.names = append(r.names, "no_answer") }
func (r *kindNames) VisitSettled()      { r.names = append(r.names, "settled") }

func TestKindAcceptTellsEachKind(t *testing.T) {
	var got kindNames
	for _, x := range []report.Kind{report.KindWaitingOnYou(), report.KindWorking(), report.KindAnswered(), report.KindNoAnswer(), report.KindSettled()} {
		x.Accept(&got)
	}
	if want := []string{"waiting_on_you", "working", "answered", "no_answer", "settled"}; !slices.Equal(got.names, want) {
		t.Errorf("Accept told %q, want %q", got.names, want)
	}
}

func TestTheZeroStateIsADefect(t *testing.T) {
	var zero report.State
	raises(t, "report.State.Accept: the zero State", func() { zero.Accept(nil) })
}

// stateNames is the test's own visitor: it keeps the name of each state it is told.
type stateNames struct{ names []string }

func (r *stateNames) VisitWorking()       { r.names = append(r.names, "working") }
func (r *stateNames) VisitWaitingOnYou()  { r.names = append(r.names, "waiting_on_you") }
func (r *stateNames) VisitDoneForReview() { r.names = append(r.names, "done_for_review") }
func (r *stateNames) VisitStuck()         { r.names = append(r.names, "stuck") }

func TestStateAcceptTellsEachState(t *testing.T) {
	var got stateNames
	for _, x := range []report.State{report.StateWorking(), report.StateWaitingOnYou(), report.StateDoneForReview(), report.StateStuck()} {
		x.Accept(&got)
	}
	if want := []string{"working", "waiting_on_you", "done_for_review", "stuck"}; !slices.Equal(got.names, want) {
		t.Errorf("Accept told %q, want %q", got.names, want)
	}
}
