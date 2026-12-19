package assistant

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/i18n"
)

// noteRoundOverlap records a scheduled round as skipped when its task_plan was refused because a to-do of the same
// schedule's earlier round still covers the work (#20861's overlap rules): the round started, so its run said "ok",
// and only the round's own conversation saw the refusal. The schedule's history now says the round was skipped and
// why, as a run skipped for a busy conversation does (errTaskBusy). Any other refusal, and a round of another
// schedule, leaves the run as it is.
func (s *Service) noteRoundOverlap(ctx context.Context, machine, session string, err error) {
	var overlap dispatchOverlap
	if !errors.As(err, &overlap) || overlap.todoID == "" {
		return
	}
	round, ok := s.schedule().ScheduledRoundOf(ctx, machine, session)
	if !ok {
		return
	}
	todo, ok := s.todoNow(overlap.todoID)
	if !ok || todo.Origin == "" || todo.Origin == session {
		return
	}
	sc, err := s.schedule().LockedSchedule(ctx)
	if err != nil {
		return
	}
	var current schedule.ScheduleRun
	var found, earlier bool
	for i := len(sc.Runs) - 1; i >= 0; i-- {
		r := sc.Runs[i]
		if r.RefID != round.ID {
			continue
		}
		if r.SessionID == session && !found {
			current, found = r, true
		}
		if r.SessionID == todo.Origin {
			earlier = true
		}
	}
	sc.Mu.Unlock()
	if !found || !earlier || current.Status != schedule.RunOK {
		return
	}
	s.schedule().UpdateRun(current, schedule.RunSkipped, i18n.Err("assistant-schedule.previous_round_task_running", i18n.Args{"title": todo.Title}).Error())
}
