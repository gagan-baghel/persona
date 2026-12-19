package svc

import "strings"

type kbState struct{ notes []string }

// kbAdd adds a note.
func (s *Service) kbAdd(note string) {
	s.kbMu.Lock()
	defer s.kbMu.Unlock()
	s.kb.notes = append(s.kb.notes, oneLine(note))
	s.logf("kb: %d notes", len(s.kb.notes))
}

func (s *Service) kbSummary() string {
	s.kbMu.Lock()
	defer s.kbMu.Unlock()
	return s.language() + ": " + strings.Join(s.kb.notes, "; ") + " " + kbDays(s.recordingDays(2))
}
