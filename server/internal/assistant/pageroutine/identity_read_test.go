package pageroutine

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/sessionauth"
)

// scheduleOn is scheduleOnly with st as the settings store.
type scheduleOn struct {
	scheduleOnly
	st platform.Store
}

func (s scheduleOn) Store() platform.Store { return s.st }

// A conversation with no recorded origin is looked up in the schedule's delayed waits. With no settings store there are
// none to recover a start from, which is no routine, not a failed read; a store whose read fails is still an identity
// failure, and IsConversation then withholds what a routine is withheld (#34674).
func TestPageRoutineOfWithoutStoreOrWithAFailedRead(t *testing.T) {
	ctx := context.Background()
	failing := &platformtest.MemStore{}
	failing.FailKey(schedule.DelayedWaitsKey, errors.New("database unavailable"))
	for _, tc := range []struct {
		name    string
		sched   *schedule.Component
		wantErr bool
	}{
		{name: "no settings store", sched: schedule.New(scheduleOnly{})},
		{name: "delayed waits read fails", sched: schedule.New(scheduleOn{st: failing}), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, fake := newFake(t)
			c := New(&startingHost{fakeHost: fake, starts: &sessionauth.PageRoutineStartBook{}, sched: tc.sched})
			routine, page, ok, err := c.Of(ctx, "server", "conv-1")
			var identity *sessionauth.PageRoutineAuthorization
			if tc.wantErr != errors.As(err, &identity) || ok || routine != "" || page != "" {
				t.Fatalf("Of = %q, %q, %v, %v; want no routine and identity error %v", routine, page, ok, err, tc.wantErr)
			}
			// What a routine's run is withheld (watch_source, inbox_reconcile, notify_user, …) is withheld while its
			// identity is unreadable.
			if got := c.IsConversation(ctx, "server", "conv-1"); got != tc.wantErr {
				t.Fatalf("IsConversation = %v, want %v", got, tc.wantErr)
			}
		})
	}
}
