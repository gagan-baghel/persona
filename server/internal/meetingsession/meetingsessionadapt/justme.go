package meetingsessionadapt

import (
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/meetingsession"
	"github.com/nwverse/persona/server/internal/meetingsessionwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// JustMeFromRecord reconstructs the core Just me mark from a frozen settings row.
func JustMeFromRecord(rec meetingsessionwire.JustMeRecord) (out outcome.Of[meetingsession.JustMe, meetingsession.Fail]) {
	ref, f := outcome.Unpack(meetingsession.ParseRef(string(rec.MachineID), string(rec.SessionID)))
	if f != nil {
		return out.Err(f)
	}
	j := meetingsession.NewJustMe(ref, instant.At(rec.SentAt))
	if rec.Started {
		j = j.MarkStarted()
	}
	if !rec.EndedAt.IsZero() {
		held := meetingsession.HoldReleased()
		if rec.Held {
			held = meetingsession.HoldHeld()
		}
		j = j.EndAt(instant.At(rec.EndedAt), held)
	}
	return out.Ok(j)
}

// JustMeToRecord projects a core Just me mark to the frozen settings row.
func JustMeToRecord(j meetingsession.JustMe) meetingsessionwire.JustMeRecord {
	var w justMeWire
	j.Accept(&w)
	rec := meetingsessionwire.JustMeRecord{
		MachineID: wireids.MachineID(w.machine),
		SessionID: wireids.SessionID(w.session),
		SentAt:    instantTime(w.sentAt),
		Started:   w.stage.Started(),
		Held:      w.hold.IsHeld(),
	}
	w.endedAt.Match(func(at instant.Instant) { rec.EndedAt = instantTime(at) }, func() {})
	return rec
}

// justMeWire collects a JustMe's parts.
type justMeWire struct {
	machine string
	session string
	sentAt  instant.Instant
	stage   meetingsession.TurnStage
	endedAt opt.Option[instant.Instant]
	hold    meetingsession.Hold
}

func (w *justMeWire) VisitJustMeRef(r meetingsession.Ref) {
	r.Accept(refVisitor{machine: &w.machine, session: &w.session})
}
func (w *justMeWire) VisitJustMeSentAt(at instant.Instant)        { w.sentAt = at }
func (w *justMeWire) VisitJustMeStage(s meetingsession.TurnStage) { w.stage = s }
func (w *justMeWire) VisitJustMeEndedAt(e opt.Option[instant.Instant]) {
	w.endedAt = e
}
func (w *justMeWire) VisitJustMeHold(h meetingsession.Hold) { w.hold = h }
