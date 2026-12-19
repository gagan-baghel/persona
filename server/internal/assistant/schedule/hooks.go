package schedule

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/routinecheck"
)

// The schedule component's test hooks (#23799): what only the root's integration tests take of its state, which they
// seed and read through the Service. Each goes when the last test that uses it moves into the component.

// SchedState is the schedule: its tasks, runs and failure notices, and the runs under way (schedule.go).
func (c *Component) SchedState() *Schedule { return &c.sched }

// RoutineCheckState is the run_if checks' approval cards (schedule_check.go).
func (c *Component) RoutineCheckState() *routinecheck.ApprovalBook { return &c.routineChecks }

// WakeOnState is the chats follow-ups wait on for a reply (schedule_wake_on.go).
func (c *Component) WakeOnState() *wakeOnBook { return &c.wakeOns }

// SetRetryNow has a due retry check the task's time against now instead of time.Now (retryStillDueChecked).
func (c *Component) SetRetryNow(now func() time.Time) { c.retryNow = now }

// SetFailureNoticeNow has failure-notice settlement and backoff read now instead of time.Now
// (schedule_failure_notices.go).
func (c *Component) SetFailureNoticeNow(now func() time.Time) { c.failureNoticeNow = now }

// SetTurnPoll has a run's watcher read its turn every d instead of every TurnPollInterval (waitTurnEndTracked,
// waitRunBackground).
func (c *Component) SetTurnPoll(d time.Duration) { c.turnPoll = d }

// TurnPoll is the poll SetTurnPoll set (0: TurnPollInterval), which the tests' waits are multiples of.
func (c *Component) TurnPoll() time.Duration { return c.turnPoll }
