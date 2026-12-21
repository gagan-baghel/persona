package meetingsessionadapt

import (
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/meetingsession"
	"github.com/nwverse/persona/server/internal/meetingsessionwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// TurnFromRecord reconstructs the core mark from a frozen settings row. It replays the persisted started/ended state
// through the core transitions so the core owns every validity rule. A row without a machine or session id fails.
func TurnFromRecord(rec meetingsessionwire.TurnRecord) (out outcome.Of[meetingsession.Turn, meetingsession.Fail]) {
	ref, f := outcome.Unpack(meetingsession.ParseRef(string(rec.MachineID), string(rec.SessionID)))
	if f != nil {
		return out.Err(f)
	}
	var domain meetingsession.DomainID
	if raw := string(rec.DomainID); raw != "" {
		d, df := outcome.Unpack(meetingsession.ParseDomainID(raw))
		if df != nil {
			return out.Err(df)
		}
		domain = d
	}
	audience := meetingsession.AudienceAgent()
	if rec.Persona {
		audience = meetingsession.AudiencePersona()
	}
	turn := meetingsession.NewTurn(ref, domain, instant.At(rec.SentAt), audience)
	if rec.Started {
		turn = turn.MarkStarted()
	}
	if !rec.EndedAt.IsZero() {
		turn = turn.EndAt(instant.At(rec.EndedAt))
	}
	return out.Ok(turn)
}

// TurnToRecord projects a core mark to the frozen settings row, preserving the historical JSON tags.
func TurnToRecord(turn meetingsession.Turn) meetingsessionwire.TurnRecord {
	var w turnWire
	turn.Accept(&w)
	rec := meetingsessionwire.TurnRecord{
		MachineID: wireids.MachineID(w.machine),
		SessionID: wireids.SessionID(w.session),
		DomainID:  meetingsessionwire.DomainID(w.domain),
		SentAt:    instantTime(w.sentAt),
		Started:   w.stage.Started(),
		Persona:   w.audience.IsPersona(),
	}
	w.endedAt.Match(func(at instant.Instant) { rec.EndedAt = instantTime(at) }, func() {})
	return rec
}

// turnWire collects a Turn's parts through its visitor.
type turnWire struct {
	machine  string
	session  string
	domain   string
	sentAt   instant.Instant
	stage    meetingsession.TurnStage
	endedAt  opt.Option[instant.Instant]
	audience meetingsession.Audience
}

func (w *turnWire) VisitTurnRef(r meetingsession.Ref) {
	r.Accept(refVisitor{machine: &w.machine, session: &w.session})
}
func (w *turnWire) VisitTurnDomain(d meetingsession.DomainID) { w.domain = d.Wire() }
func (w *turnWire) VisitTurnSentAt(at instant.Instant)        { w.sentAt = at }
func (w *turnWire) VisitTurnStage(s meetingsession.TurnStage) { w.stage = s }
func (w *turnWire) VisitTurnEndedAt(e opt.Option[instant.Instant]) {
	w.endedAt = e
}
func (w *turnWire) VisitTurnAudience(a meetingsession.Audience) { w.audience = a }

// refVisitor reads a Ref's two ids.
type refVisitor struct {
	machine *string
	session *string
}

func (v refVisitor) VisitRef(m meetingsession.MachineID, s meetingsession.SessionID) {
	*v.machine = m.Wire()
	*v.session = s.Wire()
}

// instantTime turns a core instant back into the UTC time the wire and JSON use.
func instantTime(at instant.Instant) time.Time {
	if !at.Known() {
		return time.Time{}
	}
	return time.Unix(0, at.Wire()).UTC()
}
