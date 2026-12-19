package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/runtimebusy"
	"github.com/nwverse/persona/server/internal/assistant/startfailure"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The runtime-busy queue. A runtime on the target computer can refuse a start before it sends anything because it has
// no room right now: the Antigravity companion's shared worker pool is full (agy_pool_full), it is restarting for an
// update (agy_upgrading), or other work did not settle in time (agy_cold_start_timeout). Each of these says
// delivered "none" and retryable true (runtimebusy.Refusal). Such a refusal is not a failed start: like an
// admission-gate refusal (task_queue.go) the task stays open, its card reads as waiting, and the admission queue loop
// starts it again once a minute until it starts or has waited runtime_busy_max_wait_minutes (assistant.admission; one
// hour by default). Only then does it fail, and only then do its supervisor and owner hear of it. Before, the refusal
// failed the task at once and escalated it although the pool frees up by itself as soon as another task ends.

const (
	// runtimeBusyQueueKey marks a task waiting for a busy runtime on its computer. It is also the i18n key of the
	// card's reason.
	runtimeBusyQueueKey = "assistant-tasks.runtime_busy_queued"
	// runtimeBusyRetryInterval is the wait between a busy refusal and the next start attempt; the queue loop sweeps
	// once a minute, so this is "the next sweep".
	runtimeBusyRetryInterval = time.Minute
	// runtimeBusyMaxWaitDefault bounds how long a task may wait for a busy runtime when the setting does not say.
	runtimeBusyMaxWaitDefault = time.Hour
)

// runtimeBusyRefused: err is a runtime's refusal of a start for want of room right now (runtimebusy.Refusal).
func runtimeBusyRefused(err error) bool {
	_, ok := runtimebusy.Refusal(err)
	return ok
}

// runtimeBusyWaitKey reports whether a queue record waits for room in a runtime: refused by the runtime itself
// (runtimeBusyQueueKey) or held back by the gate because the runtime reported its pool full
// (admissionRuntimePoolFullKey). Both share one stretch and the runtime_busy_max_wait_minutes budget.
func runtimeBusyWaitKey(key string) bool {
	return key == runtimeBusyQueueKey || key == admissionRuntimePoolFullKey
}

// runtimeBusyExpired reports whether q waited for a busy runtime past its budget. Every path that can start a queued
// task checks it, the request gate's included, since the generic bounds (queueExpired) leave this wait out.
func (s *Service) runtimeBusyExpired(ctx context.Context, q *TaskQueue, now time.Time) bool {
	return q != nil && runtimeBusyWaitKey(q.Key) && now.Sub(q.QueuedAt) >= s.runtimeBusyMaxWait(ctx)
}

// runtimeBusyMaxWait is the longest a task waits for a busy runtime before its start fails.
func (s *Service) runtimeBusyMaxWait(ctx context.Context) time.Duration {
	return runtimeBusyMaxWaitOf(s.admissionSettings(ctx))
}

func runtimeBusyMaxWaitOf(cfg AdmissionSettings) time.Duration {
	if cfg.RuntimeBusyMaxWaitMinutes != nil && *cfg.RuntimeBusyMaxWaitMinutes > 0 {
		return time.Duration(*cfg.RuntimeBusyMaxWaitMinutes) * time.Minute
	}
	return runtimeBusyMaxWaitDefault
}

// runtimeBusyReason words the wait on the task's card in the owner's language.
func (s *Service) runtimeBusyReason(ctx context.Context, machine, code string) string {
	l := s.lang(ctx)
	why := "assistant-tasks.runtime_busy_other"
	switch code {
	case proto.CodeAgyPoolFull:
		why = "assistant-tasks.runtime_busy_pool_full"
	case proto.CodeAgyUpgrading:
		why = "assistant-tasks.runtime_busy_upgrading"
	}
	if machine == "" {
		machine = i18n.T(l, "assistant-tasks.runtime_busy_this_computer")
	}
	return i18n.T(l, runtimeBusyQueueKey, i18n.Args{
		"why":   i18n.T(l, why, i18n.Args{"machine": machine}),
		"limit": startfailure.WaitWords(l, s.runtimeBusyMaxWait(ctx)), // "1 hour", never "1h0m0s" (#24265)
	})
}

// runtimeBusyQueueEntry is the queue record for a busy refusal at now. A stretch already waiting on a busy runtime
// keeps its start, so the wait budget counts from the first refusal; any other earlier wait starts a new stretch.
func runtimeBusyQueueEntry(now time.Time, reason string, retry bool, before *TaskQueue) TaskQueue {
	q := TaskQueue{Reason: reason, Key: runtimeBusyQueueKey, Attempt: 1, QueuedAt: now,
		NextAt: now.Add(runtimeBusyRetryInterval), Retry: retry}
	if before != nil && runtimeBusyWaitKey(before.Key) {
		q.QueuedAt, q.Attempt, q.Retry = before.QueuedAt, before.Attempt+1, before.Retry
	}
	return q
}

// queueRuntimeBusy parks a task whose start a busy runtime refused instead of failing it. Nothing ran on the computer
// (delivered "none"), and the admission claim the start held is released in runPlanTaskStart's defer, so the waiting
// task holds no slot.
func (s *Service) queueRuntimeBusy(planID string, i int, t PlanTask, err error, retry bool) {
	ctx, cancel := context.WithTimeout(context.Background(), taskFailTimeout)
	defer cancel()
	if todo, ok := s.todoNow(t.TodoID); !ok || todo.DoneAt != nil || todo.Cancelled() {
		s.clearAdmissionQueue(ctx, planID, i, t.TodoID)
		return
	}
	code, _ := runtimebusy.Refusal(err)
	now := time.Now().UTC()
	reason := s.runtimeBusyReason(ctx, t.Machine, code)
	var q TaskQueue
	if perr := s.patchPlanTask(ctx, planID, i, func(pt *PlanTask) {
		if pt.TodoID != t.TodoID {
			return
		}
		q = runtimeBusyQueueEntry(now, reason, retry, pt.Queue)
		pt.run = t.run
		pt.Queue = &q
		pt.Placement = queuedPlacement(t, &q)
		pt.Error, pt.ErrorCode, pt.ErrorArgs = "", "", nil
	}); perr != nil {
		s.logf("task %s: runtime busy queue: persist: %v", t.TodoID, perr)
		return
	}
	if q.Attempt == 0 {
		return // the plan no longer holds this task
	}
	s.logf("task %s: runtime on %s refused the start as busy (%s); queued, attempt %d, waiting since %s",
		t.TodoID, t.Machine, code, q.Attempt, q.QueuedAt.Format(time.RFC3339))
}
