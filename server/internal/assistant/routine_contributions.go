package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
)

// prepareRoutineFacts runs only as part of dispatch. No provider sees private routine
// settings, the prompt, the session, or any of the built-in facts.
func (s *Service) prepareRoutineFacts(ctx context.Context, task *schedule.Task, at time.Time, skip func() bool) bool {
	if !task.Facts && !task.Report {
		return false
	}
	ctx = s.moduleRuntime.Capture(ctx)
	var lang string
	if source, ok := s.ext.(modapi.RoutineContributionSource); ok {
		day := at.In(s.location(ctx)).Format(time.DateOnly)
		lang = string(s.botLang(ctx))
		task.RoutineContributions = source.RoutineContributions(ctx, day, lang)
	}
	runner, briefing := s.briefingRunner(ctx)
	includeAgedDecisions := task.Facts && task.Repeat == schedule.RepeatDaily && briefing
	if includeAgedDecisions {
		task.AgedDecisions = s.agedDecisionBrief(ctx, at)
	}
	var base string
	if briefing {
		if task.AgedDecisions != "" {
			skip = nil
		}
		var skipped bool
		base, skipped, briefing = runner.Prepare(ctx, s.briefTaskInfo(ctx, *task), at, skip)
		if skipped {
			return true
		}
	}
	if !briefing && task.Report {
		base = s.northStarRunFacts(ctx, at)
	}
	task.PreparedBriefing = briefing
	task.FactsText = prompts.RenderRoutineContributions(base, lang, task.RoutineContributions)
	if includeAgedDecisions && briefing {
		task.FactsText = strings.TrimSpace(task.FactsText + "\n\n" + task.AgedDecisions)
	}
	return false
}

const routineContributionNoticePrefix = "feed_routine_contributions_"

// Facts runs already include the contributions on their fixed brief item. For a
// report-only run or a build without the briefing module, use a plain conversation
// notice. One durable ID covers retries and a manager restart for the same occurrence.
func (s *Service) writeRoutineContributionNotice(run schedule.ScheduleRun, task schedule.Task) {
	if len(task.RoutineContributions) == 0 || task.Facts && task.PreparedBriefing {
		return
	}
	var sources []string
	for _, contribution := range task.RoutineContributions {
		sources = append(sources, strings.Join(contribution.PlainLines(), "\n"))
	}

	key := sha256.Sum256([]byte(run.RefID + "\x00" + run.Due.UTC().Format(time.RFC3339Nano)))
	id := routineContributionNoticePrefix + hex.EncodeToString(key[:16])
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := s.appendFeedOnce(ctx, id, run.SessionID, feedNotice, run.RefID, noticeBody{Text: strings.Join(sources, "\n\n")})
	if err != nil {
		s.logf("routine %s: could not write extension contributions: %v", run.RefID, err)
	}
}
