package assistant

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// The topic routes' reads of the direction and to-do state (the to-do clusters' files): which machine a request's
// conversation runs on, whether its board outlives the conversation, and the linked to-dos' views. They stay in the
// root beside the state they read.

func (s *Service) conversationTopicRequestMachine(ctx context.Context, id string) string {
	return s.directionMachine(ctx, s.settings(ctx), id)
}

// conversationTopicBoardPersistent says whether the board of machine's conversation id outlives the conversation, with
// the settings as they are now.
func (s *Service) conversationTopicBoardPersistent(ctx context.Context, machine, id string) bool {
	return s.conversationTopicPersistent(ctx, s.settings(ctx), machine, id)
}

func (s *Service) conversationTopicPersistent(ctx context.Context, cfg Settings, machine, id string) bool {
	if id == "" || machine == "" {
		return false
	}
	if id == cfg.Main {
		return s.sameMachine(machine, cfg.mainRouteMachine())
	}
	if slices.Contains(cfg.Leaders, id) {
		return s.sameMachine(machine, s.directionMachine(ctx, cfg, id))
	}
	return false
}

func (s *Service) conversationTopicTodoViews(ctx context.Context, topics []db.AssistantConversationTopicRow) map[string]assistantwire.ConversationTopicTodoProjection {
	out := map[string]assistantwire.ConversationTopicTodoProjection{}
	ids := map[string]bool{}
	for _, topic := range topics {
		if topic.DeletedAt == nil && topic.TodoID != "" {
			ids[topic.TodoID] = true
			out[topic.TodoID] = assistantwire.ConversationTopicTodoProjection{State: "missing"}
		}
	}
	if len(ids) == 0 {
		return out
	}
	rows, err := s.listedTodosOf(ctx, false, ids)
	if err != nil {
		for id := range ids {
			out[id] = assistantwire.ConversationTopicTodoProjection{State: "unavailable"}
		}
		return out
	}
	cfg, _ := s.settingsLastGood(ctx)
	projection := s.projectTodoRows(ctx, rows, s.todoViewNow(), s.todoSupersededFor(rows, s.todoViewNow()), cfg, true)
	applyTodoProjection(rows, projection)
	if projection.err != nil {
		for id := range ids {
			out[id] = assistantwire.ConversationTopicTodoProjection{State: "unavailable"}
		}
		return out
	}
	for i := range rows {
		summary := projection.views[i]
		out[rows[i].ID] = assistantwire.ConversationTopicTodoProjection{State: "available", Summary: &summary}
	}
	return out
}
