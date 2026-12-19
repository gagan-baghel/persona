package journey

import (
	"cmp"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Build assembles the complete read projection. It performs no I/O and never invents timestamps or unavailable history.
func Build(in Input) assistantwire.TodoJourney {
	events := legacyEvents(in)
	events = appendLifecycleObservation(events, in.Todo)
	events = appendRuns(events, in.Todo.Agents)
	sortEvents(events)
	out := assistantwire.TodoJourney{
		TodoID: in.Todo.ID,
		Title:  in.Todo.Title,
		Events: make([]assistantwire.TodoJourneyEvent, 0, len(events)),
		Lifecycle: assistantwire.TodoJourneyLifecycle{
			State: in.Todo.LifecycleState, LastReviewedAt: in.Todo.LastReviewedAt, ReviewCount: in.Todo.ReviewCount,
			ReviewAt: in.Todo.ReviewAt, ExpiresAt: in.Todo.ExpiresAt, ReviewIntervalSec: in.Todo.ReviewIntervalSec,
		},
		Graph:            buildGraph(in),
		AdaptiveVisual:   in.AdaptiveVisual,
		FreshnessSignals: in.FreshnessSignals,
		HistoryLimits: []assistantwire.TodoJourneyHistoryLimit{
			assistantwire.TodoJourneyHistoryReopensLatestOnly,
			assistantwire.TodoJourneyHistoryReviewsBounded,
			assistantwire.TodoJourneyHistoryFieldEdits,
			assistantwire.TodoJourneyHistoryRunOutcomes,
			assistantwire.TodoJourneyHistoryRunActivity,
			assistantwire.TodoJourneyHistoryTopologyCurrent,
		},
	}
	for _, event := range events {
		out.Events = append(out.Events, assistantwire.TodoJourneyEvent{
			ID: event.legacy.ID, At: event.legacy.At, Category: assistantwire.TodoJourneyEventCategory(event.legacy.Category),
			Code: assistantwire.TodoJourneyEventCode(event.legacy.Kind), Params: event.params,
			Ref: event.legacy.Ref, URL: event.legacy.URL, DeepLink: event.deepLink,
		})
	}
	out.Count = len(out.Events)
	out.Progress = progress(in)
	out.NextAction = nextAction(in, out.Progress.Runs)
	return out
}

func appendLifecycleObservation(events []synthesized, todo Todo) []synthesized {
	if todo.LastReviewedAt.IsZero() {
		return events // No observation time means no historical event; the current lifecycle fields still answer separately.
	}
	params := assistantwire.TodoJourneyEventParams{
		LifecycleState: todo.LifecycleState, ReviewCount: todo.ReviewCount, ReviewIntervalSec: todo.ReviewIntervalSec,
	}
	return append(events, event("lifecycle:observed", todo.LastReviewedAt, assistantwire.TodoJourneyCategoryLifecycle,
		assistantwire.TodoJourneyEventLifecycleObserved, "", params))
}

func appendRuns(events []synthesized, agents []Agent) []synthesized {
	for _, agent := range agents {
		params := assistantwire.TodoJourneyEventParams{MachineID: agent.MachineID, SessionID: agent.SessionID, Error: assistantwire.TodoJourneyError(strings.TrimSpace(string(agent.StartError)))}
		key := string(agent.MachineID) + "/" + string(agent.SessionID)
		link := sessionDeepLink(string(agent.MachineID), string(agent.SessionID))
		if !agent.LinkedAt.IsZero() {
			code, summary := assistantwire.TodoJourneyEventRunStarted, ""
			if strings.TrimSpace(string(agent.StartError)) != "" {
				code = assistantwire.TodoJourneyEventRunFailed
			}
			e := event("run:"+key+":started", agent.LinkedAt, assistantwire.TodoJourneyCategoryRun, code, summary, params)
			e.legacy.Ref, e.deepLink = agentRef(string(agent.MachineID), string(agent.SessionID)), link
			events = append(events, e)
		}
		if !agent.ReleasedAt.IsZero() {
			e := event("run:"+key+":finished", agent.ReleasedAt, assistantwire.TodoJourneyCategoryRun, assistantwire.TodoJourneyEventRunFinished, "", params)
			e.legacy.Ref, e.deepLink = agentRef(string(agent.MachineID), string(agent.SessionID)), link
			events = append(events, e)
		}
	}
	return events
}

func progress(in Input) assistantwire.TodoJourneyProgress {
	runs := runCounts(in.Todo.Agents)
	stage, done := in.Todo.Stage, in.Todo.StageDone || (!in.Todo.DoneAt.IsZero() || !in.Todo.CancelledAt.IsZero()) && strings.TrimSpace(string(in.Todo.StartError)) == ""
	if stage == "" {
		switch {
		case done:
			stage = "done"
		case latestReview(in.Todo.Supervision) != nil && latestReview(in.Todo.Supervision).Verdict == "accepted":
			stage = "verify"
		case runs.Active > 0:
			stage = "develop"
		case runs.Succeeded > 0:
			stage = "review"
		default:
			stage = "plan"
		}
	}
	return assistantwire.TodoJourneyProgress{Stage: stage, StageKind: in.Todo.StageKind, StageDone: done, Runs: runs,
		Reviews: supervisionReviewCount(in.Todo.Supervision), Decisions: len(in.Decisions)}
}

func runCounts(agents []Agent) assistantwire.TodoJourneyRunCounts {
	out := assistantwire.TodoJourneyRunCounts{Total: len(agents)}
	for _, agent := range agents {
		switch {
		case strings.TrimSpace(string(agent.StartError)) != "":
			out.Failed++
		case !agent.DismissedAt.IsZero():
			// A dismissed link is retained history, neither an active run nor evidence of success.
		case !agent.ReleasedAt.IsZero():
			out.Succeeded++ // Released without a start error is a cleanly completed run link, not a task-level acceptance claim.
		default:
			out.Unreleased++
			if agent.ObservedActive {
				out.Active++
			}
		}
	}
	return out
}

func supervisionReviewCount(sv *Supervision) int {
	if sv == nil {
		return 0
	}
	return len(sv.Reviews)
}

func latestReview(sv *Supervision) *Review {
	if sv == nil || len(sv.Reviews) == 0 {
		return nil
	}
	return &sv.Reviews[len(sv.Reviews)-1]
}

func firstTime(values ...time.Time) time.Time {
	for _, value := range values {
		if !value.IsZero() {
			return value
		}
	}
	return time.Time{}
}

func actionAge(now, since time.Time) int64 {
	if now.IsZero() || since.IsZero() || now.Before(since) {
		return 0
	}
	return int64(now.Sub(since) / time.Second)
}

func action(action assistantwire.TodoJourneyAction, reason assistantwire.TodoJourneyReason, target assistantwire.TodoJourneyTarget, since time.Time, now time.Time, ref string) assistantwire.TodoJourneyNextAction {
	return assistantwire.TodoJourneyNextAction{Action: action, Reason: reason, Target: target, Since: since, AgeSeconds: actionAge(now, since), Ref: ref}
}

func earliestActiveBlocker(rows []Blocker) (Blocker, bool) {
	var found Blocker
	ok := false
	for _, row := range rows {
		if row.State != "active" {
			continue
		}
		if !ok || cmp.Or(firstTime(row.CreatedAt, row.UpdatedAt).Compare(firstTime(found.CreatedAt, found.UpdatedAt)), strings.Compare(string(row.ID), string(found.ID))) < 0 {
			found, ok = row, true
		}
	}
	return found, ok
}
