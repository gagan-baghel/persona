package agenthighlights

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Role distinguishes coding Agent sessions from Assistant conversations. The zero Role is none; Build refuses it.
type Role struct{ role uint8 }

// RoleAgent is a coding Agent session eligible for the Agents list.
func RoleAgent() Role { return Role{role: 1} }

// RoleAssistant is a Persona assistant conversation, excluded from Agents Highlights.
func RoleAssistant() Role { return Role{role: 2} }

// Archive records whether a session is archived. The zero Archive is none; Build refuses it.
type Archive struct{ archive uint8 }

// ArchiveActive is an unarchived session.
func ArchiveActive() Archive { return Archive{archive: 1} }

// ArchiveArchived is an archived session, excluded from Agents Highlights.
func ArchiveArchived() Archive { return Archive{archive: 2} }

// Lineage records whether a session is a top-level root or folded under a parent. The zero Lineage is none; Build refuses it.
type Lineage struct{ lineage uint8 }

// LineageRoot is a top-level session shown directly in the Agents list.
func LineageRoot() Lineage { return Lineage{lineage: 1} }

// LineageFolded is a folded subagent or side session, excluded from top-level Highlights.
func LineageFolded() Lineage { return Lineage{lineage: 2} }

// Visibility records whether display rules allow a session to appear in the Agents list. The zero Visibility is none; Build refuses it.
type Visibility struct{ visibility uint8 }

// VisibilityShown is a visible session.
func VisibilityShown() Visibility { return Visibility{visibility: 1} }

// VisibilityHidden is hidden by a directory rule or a hidden BotMux setting.
func VisibilityHidden() Visibility { return Visibility{visibility: 2} }

// Muting records whether the owner muted the session or its space. The zero Muting is none; Build refuses it.
type Muting struct{ muting uint8 }

// MutingHeard is not muted.
func MutingHeard() Muting { return Muting{muting: 1} }

// MutingMuted is muted by the owner.
func MutingMuted() Muting { return Muting{muting: 2} }

// Pin records whether the session or its space is pinned by the user. The zero Pin is none; Build refuses it.
type Pin struct{ pin uint8 }

// PinNone is neither pinned itself nor in a pinned space.
func PinNone() Pin { return Pin{pin: 1} }

// PinSpace is inside a pinned space.
func PinSpace() Pin { return Pin{pin: 2} }

// PinSession is explicitly pinned at the session level.
func PinSession() Pin { return Pin{pin: 3} }

// PinVisitor is told which pin level applies.
type PinVisitor interface {
	VisitPinNone()
	VisitPinSpace()
	VisitPinSession()
}

// Accept tells v which pin level applies; the zero Pin is a defect.
func (p Pin) Accept(v PinVisitor) {
	switch p {
	case PinNone():
		v.VisitPinNone()
	case PinSpace():
		v.VisitPinSpace()
	case PinSession():
		v.VisitPinSession()
	default:
		defect.Raise("agenthighlights.Pin.Accept", "the zero Pin")
	}
}

// Activity is the session's current operational state for scoring. The zero Activity is none; Build refuses it.
type Activity struct{ activity uint8 }

// ActivityOffline is an offline historical session.
func ActivityOffline() Activity { return Activity{activity: 1} }

// ActivityIdle is a live idle/seen session.
func ActivityIdle() Activity { return Activity{activity: 2} }

// ActivityBackgroundWaiting is working only because of waiting background commands.
func ActivityBackgroundWaiting() Activity { return Activity{activity: 3} }

// ActivityWorking is actively working in the foreground.
func ActivityWorking() Activity { return Activity{activity: 4} }

// ActivityJustFinished is a done turn finished recently before anyone looked.
func ActivityJustFinished() Activity { return Activity{activity: 5} }

// ActivityUnread is a finished unseen turn.
func ActivityUnread() Activity { return Activity{activity: 6} }

// ActivityError is stopped on an error.
func ActivityError() Activity { return Activity{activity: 7} }

// ActivityNeedsYou is waiting on the owner.
func ActivityNeedsYou() Activity { return Activity{activity: 8} }

// NeedsYou records whether the session waits on the owner (a counted Needs you row, or an unmuted awaits reply). A
// session stopped on an error or a restart is not one: Rank lets it into the Needs you tier only while the stop is
// fresh (freshStop). The zero NeedsYou is none; Build refuses it.
type NeedsYou struct{ needsYou uint8 }

// NeedsYouNo means the session does not wait on the owner.
func NeedsYouNo() NeedsYou { return NeedsYou{needsYou: 1} }

// NeedsYouYes means the session waits on the owner.
func NeedsYouYes() NeedsYou { return NeedsYou{needsYou: 2} }

// Delegation records whose work a session is: the owner's own, a task Persona supervises on the owner's behalf,
// or work started with an external credential. The zero Delegation is none; Build refuses it.
type Delegation struct{ delegation uint8 }

// DelegationOwn is the owner's own session.
func DelegationOwn() Delegation { return Delegation{delegation: 1} }

// DelegationSupervised is a session Persona supervises for the owner: its stops go to its supervisor, and it ranks
// after the owner's own sessions in Focused.
func DelegationSupervised() Delegation { return Delegation{delegation: 2} }

// DelegationExternal is a session started by an extension or a scoped token.
func DelegationExternal() Delegation { return Delegation{delegation: 3} }

// Quiet records whether the session is marked as a quiet background task. The zero Quiet is none; Build refuses it.
type Quiet struct{ quiet uint8 }

// QuietNo is a normal session.
func QuietNo() Quiet { return Quiet{quiet: 1} }

// QuietYes is a quiet background task session.
func QuietYes() Quiet { return Quiet{quiet: 2} }

// Woke records whether the session was woken by an automated task rather than the user. The zero Woke is none; Build refuses it.
type Woke struct{ woke uint8 }

// WokeNo means not woken by an automated task.
func WokeNo() Woke { return Woke{woke: 1} }

// WokeYes means woken by an automated task.
func WokeYes() Woke { return Woke{woke: 2} }

// Todo records whether the session is linked to an open non-quiet to-do and whether it is urgent (high priority or due within 24h).
// The zero Todo is none; Build refuses it.
type Todo struct{ todo uint8 }

// TodoNone means no open non-quiet to-do is linked.
func TodoNone() Todo { return Todo{todo: 1} }

// TodoOpen means linked to an ordinary open non-quiet to-do.
func TodoOpen() Todo { return Todo{todo: 2} }

// TodoUrgent means linked to a high-priority or due-within-24h open non-quiet to-do.
func TodoUrgent() Todo { return Todo{todo: 3} }

// Direction records whether the session belongs to a standing direction. The zero Direction is none; Build refuses it.
type Direction struct{ direction uint8 }

// DirectionNone means no standing direction membership.
func DirectionNone() Direction { return Direction{direction: 1} }

// DirectionMember means the session belongs to a standing direction (filed directly or via its to-do).
func DirectionMember() Direction { return Direction{direction: 2} }

// Tier is one of the three mutually exclusive Highlights tiers. The zero Tier is none; Accept raises a defect on it.
type Tier struct{ tier uint8 }

// TierNeedsYou is the top tier for sessions waiting on the user or blocked on error.
func TierNeedsYou() Tier { return Tier{tier: 1} }

// TierFocused is the main ranked tier for pinned, active, unread, and recently engaged sessions.
func TierFocused() Tier { return Tier{tier: 2} }

// TierRecentQuiet is the collapsible LRU fallback tier for recently opened quiet sessions.
func TierRecentQuiet() Tier { return Tier{tier: 3} }

// TierVisitor is told which tier it is.
type TierVisitor interface {
	VisitNeedsYou()
	VisitFocused()
	VisitRecentQuiet()
}

// Accept tells v which tier it is; the zero Tier is a defect.
func (t Tier) Accept(v TierVisitor) {
	switch t {
	case TierNeedsYou():
		v.VisitNeedsYou()
	case TierFocused():
		v.VisitFocused()
	case TierRecentQuiet():
		v.VisitRecentQuiet()
	default:
		defect.Raise("agenthighlights.Tier.Accept", "the zero Tier")
	}
}

// Fold says whether a group starts expanded or folded by default. The zero Fold is none; Accept raises a defect on it.
type Fold struct{ fold uint8 }

// FoldOpen means the group starts expanded.
func FoldOpen() Fold { return Fold{fold: 1} }

// FoldClosed means the group starts collapsed.
func FoldClosed() Fold { return Fold{fold: 2} }

// FoldVisitor is told whether the group starts open or closed.
type FoldVisitor interface {
	VisitOpen()
	VisitClosed()
}

// Accept tells v whether the group starts open or closed; the zero Fold is a defect.
func (f Fold) Accept(v FoldVisitor) {
	switch f {
	case FoldOpen():
		v.VisitOpen()
	case FoldClosed():
		v.VisitClosed()
	default:
		defect.Raise("agenthighlights.Fold.Accept", "the zero Fold")
	}
}

// Reason explains the primary positive signal that surfaced a session in Highlights. The zero Reason is none; Accept raises a defect on it.
type Reason struct{ reason uint8 }

// ReasonNeedsYou means the session needs user action or hit an error.
func ReasonNeedsYou() Reason { return Reason{reason: 1} }

// ReasonPinned means the session or its space is pinned.
func ReasonPinned() Reason { return Reason{reason: 2} }

// ReasonUnread means the session has an unseen completed turn.
func ReasonUnread() Reason { return Reason{reason: 3} }

// ReasonJustFinished means the session finished recently.
func ReasonJustFinished() Reason { return Reason{reason: 4} }

// ReasonNewProgress means the session updated after the user last viewed it.
func ReasonNewProgress() Reason { return Reason{reason: 5} }

// ReasonRecentMsg means the user recently sent a message or approved a card in this session.
func ReasonRecentMsg() Reason { return Reason{reason: 6} }

// ReasonRecentOpen means the user recently opened this session.
func ReasonRecentOpen() Reason { return Reason{reason: 7} }

// ReasonWorking means the session is currently working.
func ReasonWorking() Reason { return Reason{reason: 8} }

// ReasonDirection means the session belongs to a standing direction.
func ReasonDirection() Reason { return Reason{reason: 9} }

// ReasonTodo means the session is linked to an open to-do.
func ReasonTodo() Reason { return Reason{reason: 10} }

// ReasonVisitor is told which reason surfaced the session.
type ReasonVisitor interface {
	VisitNeedsYou()
	VisitPinned()
	VisitUnread()
	VisitJustFinished()
	VisitNewProgress()
	VisitRecentMsg()
	VisitRecentOpen()
	VisitWorking()
	VisitDirection()
	VisitTodo()
}

// Accept tells v which reason surfaced the session; the zero Reason is a defect.
func (r Reason) Accept(v ReasonVisitor) {
	switch r {
	case ReasonNeedsYou():
		v.VisitNeedsYou()
	case ReasonPinned():
		v.VisitPinned()
	case ReasonUnread():
		v.VisitUnread()
	case ReasonJustFinished():
		v.VisitJustFinished()
	case ReasonNewProgress():
		v.VisitNewProgress()
	case ReasonRecentMsg():
		v.VisitRecentMsg()
	case ReasonRecentOpen():
		v.VisitRecentOpen()
	case ReasonWorking():
		v.VisitWorking()
	case ReasonDirection():
		v.VisitDirection()
	case ReasonTodo():
		v.VisitTodo()
	default:
		defect.Raise("agenthighlights.Reason.Accept", "the zero Reason")
	}
}
