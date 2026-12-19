package meetingsession_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/meetingsession"
)

// baseTime is the fixed clock every boundary test measures from.
var baseTime = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

// at is baseTime shifted by d; negative d is before the base.
func at(d time.Duration) instant.Instant { return instant.At(baseTime.Add(d)) }

// fixedRef is the m1/s1 reference used across the state-machine tests.
func fixedRef(t *testing.T) meetingsession.Ref {
	t.Helper()
	return domaintest.Ok(t, meetingsession.ParseRef("m1", "s1"))
}

// fixedDomain is the rec-1 domain link.
func fixedDomain(t *testing.T) meetingsession.DomainID {
	t.Helper()
	return domaintest.Ok(t, meetingsession.ParseDomainID("rec-1"))
}

// personaTurn is a fresh Persona-audience turn sent at d.
func personaTurn(t *testing.T, d time.Duration) meetingsession.Turn {
	t.Helper()
	return meetingsession.NewTurn(fixedRef(t), fixedDomain(t), at(d), meetingsession.AudiencePersona())
}

// agentTurn is a fresh Agent-audience turn sent at d.
func agentTurn(t *testing.T, d time.Duration) meetingsession.Turn {
	t.Helper()
	return meetingsession.NewTurn(fixedRef(t), fixedDomain(t), at(d), meetingsession.AudienceAgent())
}

// fixedJustMe is a fresh Just me mark sent at d.
func fixedJustMe(t *testing.T, d time.Duration) meetingsession.JustMe {
	t.Helper()
	return meetingsession.NewJustMe(fixedRef(t), at(d))
}

// turnParts is the typed data a Turn visitor collects for exact-value assertions.
type turnParts struct {
	machine meetingsession.MachineID
	session meetingsession.SessionID
	domain  meetingsession.DomainID
	sentAt  instant.Instant
	started bool
	ended   bool
	endedAt instant.Instant
	persona bool
}

func readTurn(t *testing.T, turn meetingsession.Turn) turnParts {
	t.Helper()
	var p turnParts
	turn.Accept(turnVisitor{p: &p})
	return p
}

type turnVisitor struct{ p *turnParts }

func (v turnVisitor) VisitTurnRef(r meetingsession.Ref) {
	r.Accept(refPartsVisitor{p: v.p})
}
func (v turnVisitor) VisitTurnDomain(d meetingsession.DomainID) { v.p.domain = d }
func (v turnVisitor) VisitTurnSentAt(a instant.Instant)         { v.p.sentAt = a }
func (v turnVisitor) VisitTurnStage(s meetingsession.TurnStage) { v.p.started = s.Started() }
func (v turnVisitor) VisitTurnEndedAt(e opt.Option[instant.Instant]) {
	e.Match(func(a instant.Instant) {
		v.p.ended = true
		v.p.endedAt = a
	}, func() {})
}
func (v turnVisitor) VisitTurnAudience(a meetingsession.Audience) { v.p.persona = a.IsPersona() }

type refPartsVisitor struct{ p *turnParts }

func (v refPartsVisitor) VisitRef(m meetingsession.MachineID, s meetingsession.SessionID) {
	v.p.machine = m
	v.p.session = s
}

// justMeParts is the typed data a JustMe visitor collects.
type justMeParts struct {
	sentAt  instant.Instant
	started bool
	ended   bool
	endedAt instant.Instant
	held    bool
}

func readJustMe(t *testing.T, j meetingsession.JustMe) justMeParts {
	t.Helper()
	var p justMeParts
	j.Accept(justMeVisitor{p: &p})
	return p
}

type justMeVisitor struct{ p *justMeParts }

func (v justMeVisitor) VisitJustMeRef(meetingsession.Ref)           {}
func (v justMeVisitor) VisitJustMeSentAt(a instant.Instant)         { v.p.sentAt = a }
func (v justMeVisitor) VisitJustMeStage(s meetingsession.TurnStage) { v.p.started = s.Started() }
func (v justMeVisitor) VisitJustMeEndedAt(e opt.Option[instant.Instant]) {
	e.Match(func(a instant.Instant) {
		v.p.ended = true
		v.p.endedAt = a
	}, func() {})
}
func (v justMeVisitor) VisitJustMeHold(h meetingsession.Hold) { v.p.held = h.IsHeld() }
