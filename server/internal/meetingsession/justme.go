package meetingsession

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// JustMe is one main-chat mark for the owner's private Just me question. It is immutable; transitions return the next
// value. The zero JustMe is no mark; only NewJustMe makes one, and every method raises a defect on it.
type JustMe struct {
	ref     Ref
	sentAt  instant.Instant
	stage   TurnStage
	endedAt opt.Option[instant.Instant]
	hold    Hold
}

// NewJustMe makes the mark a Just me message is about to start, before it is seen working.
func NewJustMe(ref Ref, sentAt instant.Instant) JustMe {
	return JustMe{
		ref:     ref,
		sentAt:  sentAt,
		stage:   TurnStageAwaiting(),
		endedAt: opt.None[instant.Instant](),
		hold:    HoldReleased(),
	}
}

// MarkStarted returns the mark seen working for the first time.
func (j JustMe) MarkStarted() JustMe {
	j.known("meetingsession.JustMe.MarkStarted")
	return JustMe{
		ref:     j.ref,
		sentAt:  j.sentAt,
		stage:   TurnStageStarted(),
		endedAt: j.endedAt,
		hold:    j.hold,
	}
}

// EndAt records the stop at at and whether background work is still held running. A repeated end keeps the first.
func (j JustMe) EndAt(at instant.Instant, held Hold) JustMe {
	j.known("meetingsession.JustMe.EndAt")
	if !j.endedAt.IsNone() {
		return j
	}
	return JustMe{
		ref:     j.ref,
		sentAt:  j.sentAt,
		stage:   j.stage,
		endedAt: opt.Some(at),
		hold:    held,
	}
}

// ContinueSameWork reopens an ended mark for the same work a background report woke: its end is decided again.
func (j JustMe) ContinueSameWork() JustMe {
	j.known("meetingsession.JustMe.ContinueSameWork")
	return JustMe{
		ref:     j.ref,
		sentAt:  j.sentAt,
		stage:   j.stage,
		endedAt: opt.None[instant.Instant](),
		hold:    HoldReleased(),
	}
}

// AwaitingStart reports the message was sent but the turn not seen starting.
func (j JustMe) AwaitingStart() bool {
	j.known("meetingsession.JustMe.AwaitingStart")
	return j.stage.Awaiting()
}

// HasStarted reports the turn was seen working.
func (j JustMe) HasStarted() bool {
	j.known("meetingsession.JustMe.HasStarted")
	return j.stage.Started()
}

// HasEnded reports the turn stopped.
func (j JustMe) HasEnded() bool {
	j.known("meetingsession.JustMe.HasEnded")
	return !j.endedAt.IsNone()
}

// IsHeld reports the stop left background work running.
func (j JustMe) IsHeld() bool {
	j.known("meetingsession.JustMe.IsHeld")
	return j.hold.IsHeld()
}

// JustMeVisitor is told every part of a JustMe mark.
type JustMeVisitor interface {
	VisitJustMeRef(Ref)
	VisitJustMeSentAt(instant.Instant)
	VisitJustMeStage(TurnStage)
	VisitJustMeEndedAt(opt.Option[instant.Instant])
	VisitJustMeHold(Hold)
}

// Accept tells v every part of the mark.
func (j JustMe) Accept(v JustMeVisitor) {
	j.known("meetingsession.JustMe.Accept")
	v.VisitJustMeRef(j.ref)
	v.VisitJustMeSentAt(j.sentAt)
	v.VisitJustMeStage(j.stage)
	v.VisitJustMeEndedAt(j.endedAt)
	v.VisitJustMeHold(j.hold)
}

// known raises a defect on the zero JustMe.
func (j JustMe) known(op string) {
	if j.ref == (Ref{}) {
		defect.Raise(op, "the zero JustMe")
	}
}
