package meetingsession_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/meetingsession"
)

// someMachineID is a valid machine id.
func someMachineID(t *testing.T) meetingsession.MachineID {
	t.Helper()
	return domaintest.Ok(t, meetingsession.ParseMachineID("machine 1"))
}

// someSessionID is a valid session id.
func someSessionID(t *testing.T) meetingsession.SessionID {
	t.Helper()
	return domaintest.Ok(t, meetingsession.ParseSessionID("session 1"))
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

func TestParseMachineIDNeverMakesTheZeroMachineID(t *testing.T) {
	var zero meetingsession.MachineID
	if someMachineID(t) == zero {
		t.Error("ParseMachineID made the zero MachineID")
	}
}

func TestParseMachineIDRefusesInvalidInput(t *testing.T) {
	got := domaintest.Fails(t, meetingsession.ParseMachineID(" "))
	if want := "invalid meetingsession.machine.empty machine"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseSessionIDNeverMakesTheZeroSessionID(t *testing.T) {
	var zero meetingsession.SessionID
	if someSessionID(t) == zero {
		t.Error("ParseSessionID made the zero SessionID")
	}
}

func TestParseSessionIDRefusesInvalidInput(t *testing.T) {
	got := domaintest.Fails(t, meetingsession.ParseSessionID(" "))
	if want := "invalid meetingsession.session.empty session"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheZeroPhaseIsADefect(t *testing.T) {
	var zero meetingsession.Phase
	raises(t, "meetingsession.Phase.Accept: the zero Phase", func() { zero.Accept(nil) })
}

// phaseNames is the test's own visitor: it keeps the name of each phase it is told.
type phaseNames struct{ names []string }

func (r *phaseNames) VisitIdle()    { r.names = append(r.names, "idle") }
func (r *phaseNames) VisitSending() { r.names = append(r.names, "sending") }
func (r *phaseNames) VisitRunning() { r.names = append(r.names, "running") }
func (r *phaseNames) VisitEnded()   { r.names = append(r.names, "ended") }

func TestPhaseAcceptTellsEachPhase(t *testing.T) {
	var got phaseNames
	for _, x := range []meetingsession.Phase{meetingsession.PhaseIdle(), meetingsession.PhaseSending(), meetingsession.PhaseRunning(), meetingsession.PhaseEnded()} {
		x.Accept(&got)
	}
	if want := []string{"idle", "sending", "running", "ended"}; !slices.Equal(got.names, want) {
		t.Errorf("Accept told %q, want %q", got.names, want)
	}
}
