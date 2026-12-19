package privacy

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Track says whether the source space is registered in the track registry. The zero Track is invalid; only
// its constructors make one, and every method raises a defect on it.
type Track struct{ track uint8 }

// TrackRegistered is a space known to the track registry (including the main space).
func TrackRegistered() Track { return Track{track: 1} }

// TrackUnknown is a space absent from the track registry; it always requires owner confirmation.
func TrackUnknown() Track { return Track{track: 2} }

// TrackVisitor is told whether the source space is registered.
type TrackVisitor interface {
	VisitRegistered()
	VisitUnknown()
}

// Accept tells v whether x is registered; the zero Track is a defect.
func (x Track) Accept(v TrackVisitor) {
	switch x.track {
	case 1:
		v.VisitRegistered()
	case 2:
		v.VisitUnknown()
	default:
		defect.Raise("privacy.Track.Accept", "the zero Track")
	}
}

func (x Track) known(where string) {
	var zero Track
	if x == zero {
		defect.Raise(where, "the zero Track")
	}
}

// Confirm says whether a set of categories and rules requires outbound confirmation. The zero Confirm is
// invalid; only its constructors make one, and every method raises a defect on it.
type Confirm struct{ confirm uint8 }

// ConfirmNone says the categories do not require outbound confirmation.
func ConfirmNone() Confirm { return Confirm{confirm: 1} }

// ConfirmRequired says the categories require outbound confirmation.
func ConfirmRequired() Confirm { return Confirm{confirm: 2} }

// ConfirmVisitor is told whether outbound confirmation is required.
type ConfirmVisitor interface {
	VisitConfirmNone()
	VisitConfirmRequired()
}

// Accept tells v whether x requires confirmation; the zero Confirm is a defect.
func (x Confirm) Accept(v ConfirmVisitor) {
	switch x.confirm {
	case 1:
		v.VisitConfirmNone()
	case 2:
		v.VisitConfirmRequired()
	default:
		defect.Raise("privacy.Confirm.Accept", "the zero Confirm")
	}
}

func (x Confirm) known(where string) {
	var zero Confirm
	if x == zero {
		defect.Raise(where, "the zero Confirm")
	}
}

// Tag says whether text tagging completed or timed out. The zero Tag is invalid; only its constructors make
// one, and every method raises a defect on it.
type Tag struct{ tag uint8 }

// TagTagged says the text was classified (or needed no model call).
func TagTagged() Tag { return Tag{tag: 1} }

// TagTimedOut says tagging timed out or failed, so only the source space's default categories apply.
func TagTimedOut() Tag { return Tag{tag: 2} }

// TagVisitor is told whether tagging completed or timed out.
type TagVisitor interface {
	VisitTagged()
	VisitTimedOut()
}

// Accept tells v the tagging state; the zero Tag is a defect.
func (x Tag) Accept(v TagVisitor) {
	switch x.tag {
	case 1:
		v.VisitTagged()
	case 2:
		v.VisitTimedOut()
	default:
		defect.Raise("privacy.Tag.Accept", "the zero Tag")
	}
}

func (x Tag) known(where string) {
	var zero Tag
	if x == zero {
		defect.Raise(where, "the zero Tag")
	}
}

// Boundary says whether the destination stays inside the caller's custody privacy boundary. The zero Boundary is
// invalid; only its constructors make one, and every method raises a defect on it.
type Boundary struct{ boundary uint8 }

// BoundaryInside is a destination that is the caller's own custody descendant inside a non-isolated workspace.
func BoundaryInside() Boundary { return Boundary{boundary: 1} }

// BoundaryOutside is any destination outside the caller's custody boundary (another conversation, space, unowned
// agent, or external channel).
func BoundaryOutside() Boundary { return Boundary{boundary: 2} }

// BoundaryVisitor is told whether the destination is inside or outside the boundary.
type BoundaryVisitor interface {
	VisitInside()
	VisitOutside()
}

// Accept tells v the boundary; the zero Boundary is a defect.
func (x Boundary) Accept(v BoundaryVisitor) {
	switch x.boundary {
	case 1:
		v.VisitInside()
	case 2:
		v.VisitOutside()
	default:
		defect.Raise("privacy.Boundary.Accept", "the zero Boundary")
	}
}

func (x Boundary) known(where string) {
	var zero Boundary
	if x == zero {
		defect.Raise(where, "the zero Boundary")
	}
}

// Verdict is the outcome of deciding an outbound hand-off: allowed directly, or requiring the owner's confirmation.
// The zero Verdict is invalid; Decide never returns one, and every method raises a defect on it.
type Verdict struct{ verdict uint8 }

// VerdictAllow allows the hand-off without asking the owner.
func VerdictAllow() Verdict { return Verdict{verdict: 1} }

// VerdictConfirmOwner requires an explicit owner confirmation card (OwnerProposal).
func VerdictConfirmOwner() Verdict { return Verdict{verdict: 2} }

// VerdictVisitor is told the outbound decision.
type VerdictVisitor interface {
	VisitAllow()
	VisitConfirmOwner()
}

// Accept tells v the verdict; the zero Verdict is a defect.
func (x Verdict) Accept(v VerdictVisitor) {
	switch x.verdict {
	case 1:
		v.VisitAllow()
	case 2:
		v.VisitConfirmOwner()
	default:
		defect.Raise("privacy.Verdict.Accept", "the zero Verdict")
	}
}

// Allows says whether the hand-off proceeds without an owner confirmation card.
func (x Verdict) Allows() bool {
	x.known("privacy.Verdict.Allows")
	return x == VerdictAllow()
}

// RequiresOwnerConfirmation says whether the hand-off needs an owner confirmation card.
func (x Verdict) RequiresOwnerConfirmation() bool {
	x.known("privacy.Verdict.RequiresOwnerConfirmation")
	return x == VerdictConfirmOwner()
}

func (x Verdict) known(where string) {
	var zero Verdict
	if x == zero {
		defect.Raise(where, "the zero Verdict")
	}
}
