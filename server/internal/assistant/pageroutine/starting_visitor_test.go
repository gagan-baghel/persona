package pageroutine

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/sessionauth"
	"github.com/nwverse/persona/server/internal/i18n"
)

// startingHost is the fake Host with a start book that keeps its starts and a schedule of its own.
type startingHost struct {
	*fakeHost
	starts *sessionauth.PageRoutineStartBook
	sched  *schedule.Component
}

func (h *startingHost) PageRoutineRuntime() Runtime               { return h }
func (h *startingHost) Starts() *sessionauth.PageRoutineStartBook { return h.starts }
func (h *startingHost) Schedule() *schedule.Component             { return h.sched }

// scheduleOnly is the schedule's Host for these tests: no store, so the schedule reads as its default routines, which
// the test replaces; any other method the embedded nil Host would answer panics.
type scheduleOnly struct{ schedule.Host }

func (scheduleOnly) Store() platform.Store { return nil }

func (scheduleOnly) Lang(context.Context) i18n.Lang { return i18n.En }

// A routine's run asks before its start notes where it comes from (a pending start the hub made, Begin): what it asks
// is its routine's, so a routine not the owner's (Visitor), or one gone since, is not the owner's either. Any other
// conversation is not one the hub is starting for a routine.
func TestStartingVisitorIsTheRoutinesWhileItsRunStarts(t *testing.T) {
	ctx := context.Background()
	_, fake := newFake(t)
	h := &startingHost{fakeHost: fake, starts: &sessionauth.PageRoutineStartBook{}, sched: schedule.New(scheduleOnly{})}
	c := New(h)
	sc, err := h.sched.LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sc.Tasks = []schedule.Task{
		{ID: "rt_owner", Title: "Owner's page", Repeat: schedule.RepeatDaily, Time: "09:00", PageID: "pg_0000000000000001"},
		{ID: "rt_visitor", Title: "Visitor's page", Repeat: schedule.RepeatDaily, Time: "09:00", PageID: "pg_0000000000000002", Visitor: true},
	}
	sc.Mu.Unlock()
	now := time.Now().UTC()
	for _, s := range []struct{ routine, session string }{{"rt_owner", "run-owner"}, {"rt_visitor", "run-visitor"}, {"rt_gone", "run-gone"}} {
		h.starts.Begin("server", s.routine, "pg", "run_"+s.routine, s.session, now, now)
	}
	for _, tc := range []struct {
		name, session     string
		visitor, starting bool
	}{
		{"the owner's routine", "run-owner", false, true},
		{"a routine not the owner's", "run-visitor", true, true},
		{"a routine gone since", "run-gone", true, true},
		{"a conversation the hub is not starting for a routine", "other", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if visitor, starting := c.StartingVisitor(ctx, "server", tc.session); visitor != tc.visitor || starting != tc.starting {
				t.Fatalf("StartingVisitor(%q) = %v, %v; want %v, %v", tc.session, visitor, starting, tc.visitor, tc.starting)
			}
		})
	}
}
