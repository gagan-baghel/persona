package supervisors_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/supervisors"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

// someSeatConversationID is a valid conversation id.
func someSeatConversationID(t *testing.T) supervisors.SeatConversationID {
	t.Helper()
	return domaintest.Ok(t, supervisors.ParseSeatConversationID("conversation-1"))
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

func TestParseSeatConversationIDNeverMakesTheZeroSeatConversationID(t *testing.T) {
	var zero supervisors.SeatConversationID
	if someSeatConversationID(t) == zero {
		t.Error("ParseSeatConversationID made the zero SeatConversationID")
	}
}

func TestParseSeatConversationIDRefusesInvalidInput(t *testing.T) {
	got := domaintest.Fails(t, supervisors.ParseSeatConversationID(" "))
	if want := "invalid supervisors.conversation.empty conversation"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheZeroScopeIsADefect(t *testing.T) {
	var zero supervisors.Scope
	raises(t, "supervisors.Scope.Accept: the zero Scope", func() { zero.Accept(nil) })
}

// scopeNames is the test's own visitor: it keeps the name of each scope it is told.
type scopeNames struct{ names []string }

func (r *scopeNames) VisitDirection() { r.names = append(r.names, "direction") }
func (r *scopeNames) VisitSpace()     { r.names = append(r.names, "space") }

func TestScopeAcceptTellsEachScope(t *testing.T) {
	var got scopeNames
	for _, x := range []supervisors.Scope{supervisors.ScopeDirection(), supervisors.ScopeSpace()} {
		x.Accept(&got)
	}
	if want := []string{"direction", "space"}; !slices.Equal(got.names, want) {
		t.Errorf("Accept told %q, want %q", got.names, want)
	}
}

var mainSpace supervisors.Space

func TestNewSeatRefusesSeatWithoutID(t *testing.T) {
	var noSeatConversationID supervisors.SeatConversationID
	got := domaintest.Fails(t, supervisors.NewSeat(noSeatConversationID, supervisors.ScopeDirection(), mainSpace))
	if want := "invalid supervisors.seat.no_id id"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNewSeatRefusesSeatWithoutScope(t *testing.T) {
	var noScope supervisors.Scope
	got := domaintest.Fails(t, supervisors.NewSeat(someSeatConversationID(t), noScope, mainSpace))
	if want := "invalid supervisors.seat.no_scope scope"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheZeroSeatIsADefect(t *testing.T) {
	var zero supervisors.Seat
	some := domaintest.Ok(t, supervisors.NewSeat(someSeatConversationID(t), supervisors.ScopeDirection(), mainSpace))
	raises(t, "supervisors.Seat.ID: the zero Seat", func() { zero.ID() })
	raises(t, "supervisors.Seat.IsSame: the zero Seat", func() { zero.IsSame(some) })
	raises(t, "supervisors.Seat.IsSame: the zero Seat", func() { some.IsSame(zero) })
	raises(t, "supervisors.Seat.Accept: the zero Seat", func() { zero.Accept(nil) })
}

func TestTwoSeatsOfOneIdentityAreTheSame(t *testing.T) {
	a := domaintest.Ok(t, supervisors.NewSeat(someSeatConversationID(t), supervisors.ScopeDirection(), mainSpace))
	if !a.IsSame(domaintest.Ok(t, supervisors.NewSeat(someSeatConversationID(t), supervisors.ScopeDirection(), mainSpace))) {
		t.Error("two seats of one identity are not the same")
	}
}

// seatParts is the test's own visitor: it keeps the identity it is told.
type seatParts struct {
	id supervisors.SeatConversationID
}

func (r *seatParts) VisitSeatConversationID(id supervisors.SeatConversationID) { r.id = id }
func (*seatParts) VisitSpace(supervisors.Space)                                {}
func (r *seatParts) VisitScope(supervisors.Scope)                              {}

func TestSeatAcceptTellsItsIdentity(t *testing.T) {
	var got seatParts
	domaintest.Ok(t, supervisors.NewSeat(someSeatConversationID(t), supervisors.ScopeDirection(), mainSpace)).Accept(&got)
	if got.id != someSeatConversationID(t) {
		t.Error("Accept told another identity")
	}
}
