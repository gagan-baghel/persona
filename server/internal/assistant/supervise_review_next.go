package assistant

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/supervisepure"
)

func (s *Service) reviewNextStepAdvisory(ctx context.Context, parent Todo, note, reason, scope, followUpID string) string {
	texts := []string{note, reason}
	if a := lastAgent(parent); a.SessionID != "" && a.ReleasedAt == nil && a.DismissedAt == nil {
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		answer := s.lastTurnAnswer(readCtx, a.MachineID, a.SessionID)
		cancel()
		if answer == "" {
			if c, ok := s.nodeSession(a.MachineID, a.SessionID); ok {
				answer = c.LastText
			}
		}
		texts = append(texts, answer)
	}
	recommendations := supervisepure.ReviewRecommendations(texts)
	if len(recommendations) == 0 {
		return ""
	}
	var openFollowUpTexts []string
	for _, t := range s.treeTodos() {
		if t.ID == parent.ID || t.DoneAt != nil || t.Cancelled() || (t.PartOf != parent.ID && !slices.Contains(t.After, parent.ID)) {
			continue
		}
		covered := t.Title + "\n" + t.Notes
		if t.ID == followUpID {
			covered += "\n" + scope
		}
		openFollowUpTexts = append(openFollowUpTexts, covered)
	}
	return supervisepure.MissingNextStepAdvisory(recommendations, note, reason, openFollowUpTexts)
}
