package meetingsessionapp_test

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
)

// deadlineCapturingStore wraps the fake store and records the context and deadline handed to each first Setting call.
type deadlineCapturingStore struct {
	*fakeStore
	deadline    map[string]time.Time
	hasDeadline map[string]bool
}

func newDeadlineCapturingStore() *deadlineCapturingStore {
	return &deadlineCapturingStore{
		fakeStore:   newFakeStore(),
		deadline:    map[string]time.Time{},
		hasDeadline: map[string]bool{},
	}
}

func (c *deadlineCapturingStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if dl, ok := ctx.Deadline(); ok {
		c.deadline[key] = dl
		c.hasDeadline[key] = true
	} else {
		c.hasDeadline[key] = false
	}
	return c.fakeStore.Setting(ctx, key, out)
}

// TestFirstLoadsCarryTheFiveSecondDeadline pins the restored read bound: every book's one-time first settings read
// runs under a context with the five-second deadline, so a stalled store cannot hold the mutex indefinitely.
func TestFirstLoadsCarryTheFiveSecondDeadline(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		key  string
		load func(s *meetingsessionapp.Service)
	}{
		{meetingsessionapp.JustMeKey, func(s *meetingsessionapp.Service) { _ = s.JustMeNow("m", "s") }},
		{meetingsessionapp.GuestsKey, func(s *meetingsessionapp.Service) { _ = s.IsRoom("room") }},
		{meetingsessionapp.TurnsKey, func(s *meetingsessionapp.Service) { _, _ = s.TurnRunning(ctx, "m", "s") }},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			store := newDeadlineCapturingStore()
			s := meetingsessionapp.NewService(store, meetingsessionapp.WithClock(newFakeClock(appBase)))

			tc.load(s)

			if !store.hasDeadline[tc.key] {
				t.Fatalf("%s first load context has no deadline; want the five-second bound", tc.key)
			}
			remaining := time.Until(store.deadline[tc.key])
			if remaining < 4*time.Second || remaining > 5*time.Second {
				t.Fatalf("%s deadline remaining = %v; want about 5s", tc.key, remaining)
			}
		})
	}
}
