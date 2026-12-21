package supervisors

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Scope is a scope as supervisors knows it: direction or space. The zero Scope is no scope; only its constructors make
// one, and Accept raises a defect on it.
type Scope struct{ scope uint8 }

// ScopeDirection is the direction scope.
func ScopeDirection() Scope { return Scope{scope: 1} }

// ScopeSpace is the space scope.
func ScopeSpace() Scope { return Scope{scope: 2} }

// ScopeVisitor is told which scope it is.
type ScopeVisitor interface {
	VisitDirection()
	VisitSpace()
}

// Accept tells v which scope it is; the zero Scope is a defect.
func (x Scope) Accept(v ScopeVisitor) {
	switch x.scope {
	case 1:
		v.VisitDirection()
	case 2:
		v.VisitSpace()
	default:
		defect.Raise("supervisors.Scope.Accept", "the zero Scope")
	}
}
