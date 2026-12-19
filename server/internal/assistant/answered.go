package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/cardanswer"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// answeredBody and answeredItem are the record's wire shapes (assistantwire/feed.go), named so by the root's tests.
type (
	answeredBody = assistantwire.FeedAnsweredBody
	answeredItem = assistantwire.FeedAnsweredItem
)

// taskAnswered: the user dealt with a card of one of the task's agents; the conversation keeps a record of it.
func (s *Service) taskAnswered(ctx context.Context, ix proto.Interaction, r proto.Resolution, status string) {
	t, ok := s.taskOf(ctx, ix.MachineID, ix.SessionID)
	if !ok || status == "failed" {
		return
	}
	body := cardanswer.FeedBody(s.lang(ctx), ix, r) // the record stays in the language the user had when they answered
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.appendFeed(cctx, t.Origin, feedAnswered, t.ID, body); err != nil {
		s.logf("task %s: answered: %v", t.ID, err)
	}
}
