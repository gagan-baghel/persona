package assistant

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/lifecycle"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Include decisions already returned for recheck, without offering their stale answer buttons.
func (s *Service) agedDecisionBrief(ctx context.Context, now time.Time) string {
	if s.ensureTodosLoaded(ctx) != nil {
		return ""
	}
	l := s.lang(ctx)
	var rows []string
	agedSeen := map[string]struct{}{}
	for _, w := range s.acceptanceRounds(ctx, true) {
		a := &w.ask
		if a.WhyOwner != whyIrreversible || !agedTaskDecision(a, now) {
			continue
		}
		t, ok := s.todoNow(w.todo)
		if !ok || t.Supervision.state(t) != reviewNeedsUser || !decisionOpen(a, t) {
			continue
		}
		if dismissed, err := s.decisionDismissed(ctx, t); dismissed || err != nil {
			continue
		}
		agedSeen[w.todo] = struct{}{}
		rows = append(rows, "• "+clip(oneLine(t.Title), 100)+" — "+clip(oneLine(a.Reason), 160))
	}
	rows = append(rows, lifecycle.AgedBriefLinesExcluding(ctx, s.store(), agedSeen)...)
	rows = append(rows, lifecycle.ConditionBriefLines(ctx, s.store(), l)...)
	if len(rows) == 0 {
		return ""
	}
	return i18n.T(l, "assistant-reports.aged_decisions_brief") + "\n" + strings.Join(rows, "\n")
}

// The routine may run in its own chat. Put its decision list in the main feed after dispatch.
func (s *Service) writeAgedDecisionBrief(run schedule.ScheduleRun, task schedule.Task) {
	if task.AgedDecisions == "" || run.SessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	main := s.settings(ctx).Main
	if main == "" {
		return
	}
	day := run.Due.In(s.location(ctx)).Format(time.DateOnly)
	if _, err := s.appendFeedOnce(ctx, "feed_aged_decisions_"+day, main, feedNotice, "", noticeBody{Text: task.AgedDecisions}); err != nil {
		s.logf("routine %s: write aged decisions to main: %v", run.RefID, err)
	}
}
