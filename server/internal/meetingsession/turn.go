package meetingsession

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// Turn is one session's meeting-turn mark: the side exchange a meeting batch starts in an attending session. It is an
// immutable value; every transition returns the next Turn. The zero Turn is no mark; only NewTurn makes one, and every
// method raises a defect on it.
type Turn struct {
	ref      Ref
	domain   DomainID
	sentAt   instant.Instant
	stage    TurnStage
	endedAt  opt.Option[instant.Instant]
	audience Audience
}

// NewTurn makes the mark a batch was sent with: not seen starting and not ended. It refuses the zero Ref and the
// zero/unknown Audience as programmer defects, matching the core zero-value invariant: a constructed mark always
// names a real session and one of the known audiences.
func NewTurn(ref Ref, domain DomainID, sentAt instant.Instant, audience Audience) Turn {
	ref.known("meetingsession.NewTurn")
	audience.known("meetingsession.NewTurn")
	return Turn{
		ref:      ref,
		domain:   domain,
		sentAt:   sentAt,
		stage:    TurnStageAwaiting(),
		endedAt:  opt.None[instant.Instant](),
		audience: audience,
	}
}

// MarkStarted returns the mark seen working for the first time.
func (t Turn) MarkStarted() Turn {
	t.known("meetingsession.Turn.MarkStarted")
	return Turn{
		ref:      t.ref,
		domain:   t.domain,
		sentAt:   t.sentAt,
		stage:    TurnStageStarted(),
		endedAt:  t.endedAt,
		audience: t.audience,
	}
}

// EndAt returns the mark with its end recorded at at; a repeated end keeps the first time.
func (t Turn) EndAt(at instant.Instant) Turn {
	t.known("meetingsession.Turn.EndAt")
	if !t.endedAt.IsNone() {
		return t
	}
	return Turn{
		ref:      t.ref,
		domain:   t.domain,
		sentAt:   t.sentAt,
		stage:    t.stage,
		endedAt:  opt.Some(at),
		audience: t.audience,
	}
}

// AwaitingStart reports the turn was sent but never seen starting.
func (t Turn) AwaitingStart() bool {
	t.known("meetingsession.Turn.AwaitingStart")
	return t.stage.Awaiting()
}

// HasStarted reports the turn was seen working.
func (t Turn) HasStarted() bool {
	t.known("meetingsession.Turn.HasStarted")
	return t.stage.Started()
}

// HasEnded reports the turn's end was recorded.
func (t Turn) HasEnded() bool {
	t.known("meetingsession.Turn.HasEnded")
	return !t.endedAt.IsNone()
}

// IsOpen reports no end was seen yet. The tool-refusal rule uses this, not HasStarted: a batch sent whose turn has not
// started is still a meeting turn that may be running.
func (t Turn) IsOpen() bool {
	t.known("meetingsession.Turn.IsOpen")
	return t.endedAt.IsNone()
}

// IsPersona reports the mark belongs to an assistant conversation rather than an Agent.
func (t Turn) IsPersona() bool {
	t.known("meetingsession.Turn.IsPersona")
	return t.audience.IsPersona()
}

// SentAfter reports whether at is strictly after the batch was sent. A replayed prompt at or before the send belongs
// to an earlier event and must not clear the mark.
func (t Turn) SentAfter(at instant.Instant) bool {
	t.known("meetingsession.Turn.SentAfter")
	return t.sentAt.Before(at)
}

// StopEnds reports whether a session row shown stopped ends this mark: the status is a stop, the turn was seen starting
// and is still open, and the stop is either after the batch was sent or observed after a restart (when the row time is
// irrelevant).
func (t Turn) StopEnds(status StopStatus, updatedAt instant.Instant, restarted RestartState) bool {
	t.known("meetingsession.Turn.StopEnds")
	status.known("meetingsession.Turn.StopEnds")
	restarted.known("meetingsession.Turn.StopEnds")
	if !status.Accepted() || !t.HasStarted() || t.HasEnded() {
		return false
	}
	return restarted.IsRestarted() || t.SentAfter(updatedAt)
}

// PromptClears reports whether a user prompt clears the mark: only an Agent (not a Persona conversation) with an open
// turn, and the prompt either carries no spooled time or is spooled strictly after the batch was sent. A prompt spooled
// before or at the send, or one whose time cannot be read, leaves the mark; the caller treats an unparsable time as a
// non-clearing event and never calls this with a malformed instant.
func (t Turn) PromptClears(spooled opt.Option[instant.Instant]) bool {
	t.known("meetingsession.Turn.PromptClears")
	if t.IsPersona() || t.HasEnded() {
		return false
	}
	return opt.Fold(spooled, func(at instant.Instant) bool { return t.SentAfter(at) }, func() bool { return true })
}

// TurnVisitor is told every part of a Turn.
type TurnVisitor interface {
	VisitTurnRef(Ref)
	VisitTurnDomain(DomainID)
	VisitTurnSentAt(instant.Instant)
	VisitTurnStage(TurnStage)
	VisitTurnEndedAt(opt.Option[instant.Instant])
	VisitTurnAudience(Audience)
}

// Accept tells v every part of the mark.
func (t Turn) Accept(v TurnVisitor) {
	t.known("meetingsession.Turn.Accept")
	v.VisitTurnRef(t.ref)
	v.VisitTurnDomain(t.domain)
	v.VisitTurnSentAt(t.sentAt)
	v.VisitTurnStage(t.stage)
	v.VisitTurnEndedAt(t.endedAt)
	v.VisitTurnAudience(t.audience)
}

// known raises a defect on the zero Turn, which no function takes.
func (t Turn) known(op string) {
	if t.ref == (Ref{}) {
		defect.Raise(op, "the zero Turn")
	}
}
