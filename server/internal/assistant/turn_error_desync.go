package assistant

import (
	"cmp"
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/turnrecovery"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func (s *Service) invalidArgumentRecovers(ctx context.Context, c proto.Session) bool {
	return upstreamInvalidArgument(c) && s.autonomousOrchestration(ctx) && s.triageSwitches(ctx).transientOn()
}

// invalidArgumentModel returns the healthy same-launcher alternative for the second continue (never saved as the pick),
// or "" when none exists or the conversation's model is fixed (main, lead, background supervisor, user-picked or pinned).
func (s *Service) invalidArgumentModel(ctx context.Context, machine string, c proto.Session) string {
	if c.Launcher == "" || s.protectedModelConversation(ctx, machine, c.SessionID) ||
		c.ModelPick != nil && (c.ModelPick.Model != "" || c.ModelPick.Pinned) ||
		s.models().ConversationPinned(ctx, machine, c.SessionID) {
		return ""
	}
	if p, picked := s.models().ModelPickOf(ctx, machine, c.SessionID); picked && p.Model != "" {
		return ""
	}
	return s.models().OtherHealthyModel(ctx, machine, c.Launcher, c.QuotaScope(), c.Model, time.Now())
}

func (s *Service) finishInvalidArgumentStop(ctx context.Context, v *workView, machine string, c proto.Session, e *db.SessionWork) {
	e.Retries = 0
	clearWorkWake(e)
	errText := cmp.Or(e.Work.Wait, c.TurnError)
	if c.Assistant {
		e.Work.Line = turnrecovery.StoppedLine(s.lang(ctx), "upstream_invalid_argument_stopped", errText)
		s.putWork(ctx, *e)
		return
	}
	l := s.lang(ctx)
	e.Work = turnrecovery.InvalidArgumentStoppedWork(l, errText, answerLabel(l, answerHandled), answerLabel(l, answerSkip), e.TurnAt, time.Now().UTC())
	if sw := s.triageSwitches(ctx); sw.Enabled && sw.Decide && !v.isMuted(machine, c.SessionID) &&
		!s.isSupersededWorkspaceOrphan(ctx, machine, c) && !s.supervisedWorkerLauncherFailure(ctx, c) {
		e.InteractionID = s.openCard(machine, c, e.Work)
		e.Work.InteractionID = wireids.InteractionID(e.InteractionID)
	}
	s.putWork(ctx, *e)
}
