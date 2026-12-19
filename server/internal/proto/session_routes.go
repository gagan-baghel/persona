package proto

import (
	"slices"
	"time"
)

// SessionRouteKind names which Persona-side path reaches a session (#12604).
type SessionRouteKind string

// SessionRouteID identifies one candidate route within its SessionRouteKind (#12604).
type SessionRouteID string

// SessionRouteEpoch uniquely identifies one route lease generation scoped to the owning manager's process start (#12604).
type SessionRouteEpoch string

// CodeStaleRoute is returned by a node with delivered:"none" when a session write carries a route_epoch that is
// older than the session's current fence or from a retired manager process (#12604).
const CodeStaleRoute = "stale_route"

// CodeDuplicateOp is returned by the devices manager's per-session message lane with delivered:"none" when a
// concurrent write repeats an op_id/client_msg_id that is already active in that session's message lane (#12604).
const CodeDuplicateOp = "duplicate_op"

// CodeStaleInteraction is returned by the devices manager's per-session control lane with delivered:"none" when an
// answer targets an interaction ID that has already been settled (#12604).
const CodeStaleInteraction = "stale_interaction"

// SessionRouteRef identifies one Persona-side route on a computer (#12604).
type SessionRouteRef struct {
	Kind SessionRouteKind `json:"kind"`
	ID   SessionRouteID   `json:"id"`
}

// Valid reports whether r names both a route kind and a route id.
func (r SessionRouteRef) Valid() bool {
	return r.Kind != "" && r.ID != ""
}

// SessionRouteLease records the devices manager's current write lease for a multi-route session (#12604).
// Stored in SessionHierarchy so ordinary single-route rows add zero bytes to Session's size class;
// encoded as the top-level "route_lease" key only when the manager holds a lease or reports an unavailable pin.
type SessionRouteLease struct {
	Holder         SessionRouteRef   `json:"holder,omitzero"`
	Epoch          SessionRouteEpoch `json:"epoch,omitempty"`
	Pinned         *SessionRouteRef  `json:"pinned,omitempty"`
	PinUnavailable bool              `json:"pin_unavailable,omitempty"`
}

// Clone returns a deep copy of l, or nil when l is nil.
func (l *SessionRouteLease) Clone() *SessionRouteLease {
	if l == nil {
		return nil
	}
	cp := *l
	if l.Pinned != nil {
		p := *l.Pinned
		cp.Pinned = &p
	}
	return &cp
}

// SameSessionRouteLease reports whether a and b describe the same route lease state.
func SameSessionRouteLease(a, b *SessionRouteLease) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if a.Holder != b.Holder || a.Epoch != b.Epoch || a.PinUnavailable != b.PinUnavailable {
		return false
	}
	if (a.Pinned == nil) != (b.Pinned == nil) {
		return false
	}
	return a.Pinned == nil || *a.Pinned == *b.Pinned
}

// SessionRoute kind values reported on Session.Routes (#12604).
const (
	SessionRouteRuntime   SessionRouteKind = "runtime"
	SessionRouteAppServer SessionRouteKind = "app_server"
	SessionRouteTerminal  SessionRouteKind = "terminal"
)

// SessionRoute describes one Persona-side route on a computer that can reach a session (#12604).
// Stored in SessionHierarchy so ordinary single-route rows add zero bytes to Session's size class
// (TestSessionFitsItsSizeClass); encoded as the top-level "routes" key only when more than one route exists.
type SessionRoute struct {
	Kind       SessionRouteKind `json:"kind"`
	ID         SessionRouteID   `json:"id"`
	Live       bool             `json:"live"`
	Loaded     bool             `json:"loaded,omitempty"`
	Joined     bool             `json:"joined,omitempty"`
	LastActive time.Time        `json:"last_active,omitzero"`
}

// Ref returns the stable (Kind, ID) reference for this candidate route.
func (r SessionRoute) Ref() SessionRouteRef {
	return SessionRouteRef{Kind: r.Kind, ID: r.ID}
}

// SameSessionRoutes reports whether a and b describe the same ordered session route candidates.
func SameSessionRoutes(a, b []SessionRoute) bool {
	return slices.EqualFunc(a, b, func(x, y SessionRoute) bool {
		return x.Kind == y.Kind && x.ID == y.ID && x.Live == y.Live &&
			x.Loaded == y.Loaded && x.Joined == y.Joined && x.LastActive.Equal(y.LastActive)
	})
}

// Routes returns the Persona-side route candidates attached to this row, or nil for single-route rows.
// Shared with the row's other copies: not to be mutated in place.
func (s *Session) Routes() []SessionRoute {
	if s.Hierarchy == nil {
		return nil
	}
	return s.Hierarchy.Routes
}

// SetRoutes replaces the row's candidate routes without mutating other copies of the row.
// An empty slice clears the field so single-route rows omit "routes" on the wire.
func (s *Session) SetRoutes(routes []SessionRoute) {
	if SameSessionRoutes(s.Routes(), routes) {
		return
	}
	h := s.hierarchy()
	if len(routes) == 0 {
		h.Routes = nil
	} else {
		h.Routes = slices.Clone(routes)
	}
	s.setHierarchy(h)
}

// RouteLease returns the manager's current write lease for this row, or nil when none is active.
// Shared with the row's other copies: not to be mutated in place.
func (s *Session) RouteLease() *SessionRouteLease {
	if s.Hierarchy == nil {
		return nil
	}
	return s.Hierarchy.RouteLease
}

// SetRouteLease replaces the row's route lease without mutating other copies of the row.
// A nil lease clears the field so single-route rows omit "route_lease" on the wire.
func (s *Session) SetRouteLease(lease *SessionRouteLease) {
	if SameSessionRouteLease(s.RouteLease(), lease) {
		return
	}
	h := s.hierarchy()
	h.RouteLease = lease.Clone()
	s.setHierarchy(h)
}

// ExternalTurn reports whether the session's active turn was started outside Persona (#12604).
func (s *Session) ExternalTurn() bool {
	if s.Hierarchy == nil {
		return false
	}
	return s.Hierarchy.ExternalTurn
}

// SetExternalTurn marks whether the session's active turn was started outside Persona without mutating other copies
// of the row. Setting false clears the field so ordinary rows omit "external_turn" on the wire.
func (s *Session) SetExternalTurn(external bool) {
	if s.ExternalTurn() == external {
		return
	}
	h := s.hierarchy()
	h.ExternalTurn = external
	s.setHierarchy(h)
}

// GoalTurn reports whether the latest Codex turn was the thread goal's own continuation.
func (s *Session) GoalTurn() bool {
	return s.Hierarchy != nil && s.Hierarchy.GoalTurn
}

// SetGoalTurn records goal-continuation attribution without mutating shared row copies.
func (s *Session) SetGoalTurn(goal bool) {
	if s.GoalTurn() == goal {
		return
	}
	h := s.hierarchy()
	h.GoalTurn = goal
	s.setHierarchy(h)
}
