package assistant

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/conversationtopics/topicprogress"
)

// The topics' reads of a linked to-do (the to-do clusters' files): whether it is still open, and its journey, which
// the briefing port reads too. They stay in the root beside the state they read.

// conversationTopicTodoOpen says whether the to-do todoID, which a topic links, is loaded and neither merged nor
// cancelled.
func (s *Service) conversationTopicTodoOpen(ctx context.Context, todoID string) bool {
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return false
	}
	todo, ok := s.todoNow(todoID)
	return ok && todo.MergedInto == "" && todo.CancelledAt == nil
}

func conversationTopicJourneyReader(s *Service) topicprogress.JourneyReader {
	return s.conversationTopicTodoJourney
}

// conversationTopicTodoJourney is the journey of the to-do todoID, which a topic links.
func (s *Service) conversationTopicTodoJourney(ctx context.Context, todoID string) (topicprogress.JourneyInput, error) {
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return topicprogress.JourneyInput{}, err
	}
	todo, ok := s.todoNow(todoID)
	if !ok {
		return topicprogress.JourneyInput{}, errors.New("linked to-do not found")
	}
	return s.todoJourneyInput(ctx, todo, true, false)
}
