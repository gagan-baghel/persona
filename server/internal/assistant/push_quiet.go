package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/notifygate"
)

// The hub's low-distraction mode, as the assistant honours it (docs/server/server.md "Push grading"), is the
// decision-rights gate's (internal/assistant/notifygate's push_quiet.go). The root keeps the switch's type under its
// name, for service.go's pushQuiet, and the names its callers read.

// quietSwitch overrides the hub's answer in tests (notifygate.Quiet).
type quietSwitch = notifygate.Quiet

// quietModeOn says whether the hub's push tiering switch is on (notifygate.Component.QuietModeOn).
func (s *Service) quietModeOn(ctx context.Context) bool { return s.notifyGate().QuietModeOn(ctx) }

// quietHoldsAsk: low-distraction mode keeps ask a off the Feishu bot: a conclusion (task_review accepted, cannot) or a "Please verify"
// is listed by the briefing, the board and the web app instead (NoCard), as one held for a briefing is. A decision is
// not: what the owner must decide still goes out (its own push is P0, todo_ask.go).
func (s *Service) quietHoldsAsk(ctx context.Context, a *acceptAsk) bool {
	return a != nil && !decideAsk(a) && s.quietModeOn(ctx)
}

// askKind names ask a in a log line.
func askKind(a *acceptAsk) string {
	if a.Conclusion {
		return "conclusion"
	}
	return "acceptance"
}

// leaderReportLevel is the push level a leader report carries to the extensions in low-distraction mode
// (notifygate.Component.LeaderReportLevel).
func (s *Service) leaderReportLevel(ctx context.Context, kind string) string {
	return s.notifyGate().LeaderReportLevel(ctx, kind)
}
