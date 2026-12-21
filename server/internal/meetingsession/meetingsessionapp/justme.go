package meetingsessionapp

import (
	"context"

	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/meetingsession"
	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionadapt"
	"github.com/nwverse/persona/server/internal/meetingsessionwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// JustMeSent marks the Just me turn a message is about to start; the undo closure is discarded for the fire-and-forget
// send path.
func (s *Service) JustMeSent(machine, session string) {
	s.JustMeMark(machine, session)
}

// JustMeMark marks the provisional Just me turn and returns an undo that restores the previous mark (or removes this
// one) when the send did not deliver and the turn never started. A failed read yields a no-op undo, as before.
func (s *Service) JustMeMark(machine, session string) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadJustMeLocked(context.Background()); err != nil {
		return func() {}
	}
	key := s.machineKey(machine, session)
	var previous *meetingsessionwire.JustMeRecord
	if current := s.justMe[key]; current != nil {
		copy := *current
		previous = &copy
	}
	mark := &meetingsessionwire.JustMeRecord{
		MachineID: wireids.MachineID(machine),
		SessionID: wireids.SessionID(session),
		SentAt:    s.clock.Now(),
	}
	s.justMe[key] = mark
	s.saveJustMeLocked()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.loadJustMeLocked(context.Background()); err != nil {
			return
		}
		curKey := s.machineKey(machine, session)
		if s.justMe[curKey] != mark || mark.Started {
			return
		}
		if previous != nil {
			s.justMe[curKey] = previous
		} else {
			delete(s.justMe, curKey)
		}
		s.saveJustMeLocked()
	}
}

// JustMeStarted records a Just me session seen working. newTurn marks a turn after a stop; woken marks one started by
// held background work's report. The pure branch table decides begin, reopen, drop or keep.
func (s *Service) JustMeStarted(machine, session string, newTurn, woken bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadJustMeLocked(context.Background()); err != nil {
		return
	}
	key := s.machineKey(machine, session)
	rec := s.justMe[key]
	if rec == nil {
		return
	}
	mark, fail := decodeJustMe(*rec)
	if fail != nil {
		return
	}
	kind := meetingsession.StartKindSame()
	if newTurn {
		kind = meetingsession.StartKindNew()
	}
	wake := meetingsession.WakeStateLive()
	if woken {
		wake = meetingsession.WakeStateFromReport()
	}
	switch decision := meetingsession.JustMeStartDecision(mark, kind, wake); {
	case decision.Begins():
		row := meetingsessionadapt.JustMeToRecord(mark.MarkStarted())
		s.justMe[key] = &row
		s.saveJustMeLocked()
	case decision.Reopens():
		row := meetingsessionadapt.JustMeToRecord(mark.ContinueSameWork())
		s.justMe[key] = &row
		s.saveJustMeLocked()
	case decision.Drops():
		delete(s.justMe, key)
		s.saveJustMeLocked()
	case decision.Keeps():
		return
	}
}

// JustMeEnded records a Just me turn stopped; held says background work is still running. Repeated ends are idempotent.
func (s *Service) JustMeEnded(machine, session string, held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadJustMeLocked(context.Background()); err != nil {
		return
	}
	key := s.machineKey(machine, session)
	rec := s.justMe[key]
	if rec == nil {
		return
	}
	mark, fail := decodeJustMe(*rec)
	if fail != nil || !mark.HasStarted() || mark.HasEnded() {
		return
	}
	hold := meetingsession.HoldReleased()
	if held {
		hold = meetingsession.HoldHeld()
	}
	row := meetingsessionadapt.JustMeToRecord(mark.EndAt(s.Now(), hold))
	s.justMe[key] = &row
	s.saveJustMeLocked()
}

// JustMeNow is the Reader answer: the turn running or just ended is a Just me turn, or its message is on its way. An
// empty session is false; a book that cannot be read is conservatively true because the turn may be private.
func (s *Service) JustMeNow(machine, session string) bool {
	if session == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadJustMeLocked(context.Background()); err != nil {
		return true
	}
	rec := s.justMe[s.machineKey(machine, session)]
	if rec == nil {
		return false
	}
	mark, fail := decodeJustMe(*rec)
	if fail != nil {
		return true
	}
	return mark.WithinMax(instant.At(s.clock.Now()))
}
