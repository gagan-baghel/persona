package supervisors_test

import (
	"slices"
	"testing"

	s "github.com/nwverse/persona/server/internal/assistant/supervisors"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

type hops []s.SeatConversationID

func (h *hops) VisitSeatConversationID(id s.SeatConversationID) { *h = append(*h, id) }
func TestSupervisorPolicy(t *testing.T) {
	id := func(raw string) s.SeatConversationID { return outcome.Must("test", s.ParseSeatConversationID(raw)) }
	main, lead, side, bg := id("main-1"), id("lead-space-1"), id("side-1"), id("background-1")
	alpha := outcome.Must("test", s.ParseSpace("space-alpha"))
	beta := outcome.Must("test", s.ParseSpace("space-beta"))
	seat := outcome.Must("test", s.NewSeat(lead, s.ScopeSpace(), alpha))
	for _, tc := range []struct {
		self  s.SeatConversationID
		role  s.Role
		want  []s.SeatConversationID
		other bool
	}{
		{main, s.RoleMain(), hops{main}, true},
		{lead, s.RoleLeader(), hops{lead, main}, true},
		{bg, s.RoleBackground(), hops{bg, main}, false},
		{side, s.RoleSide(), hops{side, lead, main}, false},
	} {
		role := s.RoleOf(tc.self, main, bg, opt.Some(seat))
		var got hops
		s.EscalationChain(role, tc.self, lead, main).Accept(&got)
		if role != tc.role || !slices.Equal(got, tc.want) || role.CanGovern(tc.self, alpha, s.NewTarget(alpha, main, main)) != tc.other {
			t.Fatalf("%v: %v", tc.self, got)
		}
		if s.ValidateAssign(seat, role, alpha).IsOk() != (role == s.RoleSide()) {
			t.Fatal("reserved or occupied role")
		}
	}
	if s.ValidateAssign(seat, s.RoleSide(), beta).IsOk() || s.RoleLeader().CanGovern(lead, alpha, s.NewTarget(beta, main, main)) {
		t.Fatal("cross-space authority")
	}
	if !s.RoleLeader().CanGovern(lead, alpha, s.NewTarget(beta, side, lead)) || !s.RoleBackground().CanGovern(bg, alpha, s.NewTarget(beta, bg, side)) {
		t.Fatal("owned work denied")
	}
	for _, raw := range []string{" a", "a ", "a b", "a\tb", "a\u2003b"} {
		if s.ParseSeatConversationID(raw).IsOk() {
			t.Fatal(raw)
		}
	}
	var home s.Space
	var work s.Target
	var absent s.SeatConversationID
	if !s.RoleSide().CanGovern(side, alpha, s.NewTarget(alpha, side, lead)) || !s.RoleLeader().CanGovern(lead, home, work) {
		t.Fatal("owned or adoptable work")
	}
	var got hops
	s.EscalationChain(s.RoleSide(), side, absent, main).Accept(&got)
	if !slices.Equal(got, hops{side, main}) {
		t.Fatal(got)
	}
	// A direction leader whose conversation is in a supervised space hands its cards up through that space's
	// supervisor before main, as a side conversation does.
	direction := id("direction-1")
	directionSeat := outcome.Must("test", s.NewSeat(direction, s.ScopeDirection(), home))
	role := s.RoleOf(direction, main, bg, opt.Some(directionSeat))
	got = nil
	s.EscalationChain(role, direction, lead, main).Accept(&got)
	if role != s.RoleLeader() || !slices.Equal(got, hops{direction, lead, main}) {
		t.Fatalf("direction leader in a supervised space: %v %v", role, got)
	}
	got = nil
	s.EscalationChain(role, direction, absent, main).Accept(&got)
	if !slices.Equal(got, hops{direction, main}) {
		t.Fatalf("direction leader in an unsupervised space: %v", got)
	}
}
