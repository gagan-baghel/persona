package briefingadapt

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func (r *Runner) topicProgressText(lang, key string, args map[string]any) string {
	if r.prompts != nil {
		return r.prompts.Translate(lang, "assistant-briefing."+key, args)
	}
	return i18n.T(i18n.Lang(lang), "assistant-briefing."+key, i18n.Args(args))
}

func (r *Runner) topicProgressNext(lang string, row assistantwire.ConversationTopicProgress) string {
	if row.NextAction == nil {
		return row.Next
	}
	action := row.NextAction.Action
	switch action {
	case assistantwire.TodoJourneyActionRecipientInvalid, assistantwire.TodoJourneyActionExpired,
		assistantwire.TodoJourneyActionVerifyWork, assistantwire.TodoJourneyActionAnswerDecision,
		assistantwire.TodoJourneyActionUnblock, assistantwire.TodoJourneyActionRecheckStale,
		assistantwire.TodoJourneyActionReviewWait, assistantwire.TodoJourneyActionMonitorRunning,
		assistantwire.TodoJourneyActionStartOrPlan, assistantwire.TodoJourneyActionClosed:
	default:
		action = "unknown"
	}
	text := r.topicProgressText(lang, "topic_action_"+string(action), nil)
	if wait := row.NextAction.Wait; wait != nil {
		detail := clip(oneLine(wait.Reason), 160)
		if detail == "" {
			detail = clip(oneLine(wait.Target), 160)
		}
		if detail != "" {
			text += " — " + detail
		}
	}
	return text
}

func (r *Runner) topicProgressBlocker(lang string, blocker assistantwire.ConversationTopicProgressBlocker) string {
	kind := blocker.Kind
	switch kind {
	case "owner_decision", "manual_wait", "external_pr", "pr_merged", "todo_done", "todo_stage", "merge_train", "write_conflict":
	default:
		kind = "other"
	}
	label := r.topicProgressText(lang, "topic_blocker_"+string(kind), nil)
	target := clip(oneLine(blocker.TargetRef), 120)
	if target == "" {
		target = clip(oneLine(string(blocker.ID)), 80)
	}
	if target == "" {
		return label
	}
	return label + ": " + target
}

// topicProgressLines is the single owner-language row projection shared by model facts and rich/plain cards.
func (r *Runner) topicProgressLines(lang string, rows []assistantwire.ConversationTopicProgress) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		lines := []string{clip(oneLine(row.Title), 160)}
		if row.Changed != "" {
			lines = append(lines, r.topicProgressText(lang, "topic_changed", map[string]any{"text": row.Changed}))
		}
		if row.Why != "" {
			lines = append(lines, r.topicProgressText(lang, "topic_why", map[string]any{"text": row.Why}))
		} else if row.Changed == "" && row.Resolution != "" {
			lines = append(lines, r.topicProgressText(lang, "topic_current", map[string]any{"text": row.Resolution}))
		}
		if next := r.topicProgressNext(lang, row); next != "" {
			lines = append(lines, r.topicProgressText(lang, "topic_next", map[string]any{"text": next}))
		}
		if len(row.Blockers) != 0 {
			blockers := make([]string, 0, len(row.Blockers))
			for _, blocker := range row.Blockers {
				blockers = append(blockers, r.topicProgressBlocker(lang, blocker))
			}
			if more := row.BlockerTotal - len(row.Blockers); more > 0 {
				blockers = append(blockers, r.topicProgressText(lang, "topic_blockers_more", map[string]any{"n": more}))
			}
			lines = append(lines, r.topicProgressText(lang, "topic_blockers", map[string]any{"text": strings.Join(blockers, "; ")}))
		}
		out = append(out, strings.Join(lines, "\n"))
	}
	return out
}
