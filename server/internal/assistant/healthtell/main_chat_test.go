package healthtell

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

func enableMainChat(t *testing.T, c *Component, st *tellStore) {
	t.Helper()
	if err := st.PutSetting(context.Background(), settings.ProfileKey, map[string]bool{"health_main_chat": true}); err != nil {
		t.Fatal(err)
	}
}

// TestLockMainChatHonorsContextWhileHeld verifies a waiter stops as soon as its context ends instead of
// blocking on the held mutex, and that the token still moves to the next holder after release.
func TestLockMainChatHonorsContextWhileHeld(t *testing.T) {
	c, _, st := newFake(t)
	ctx := t.Context()
	enableMainChat(t, c, st)

	release, on := c.lockMainChat(ctx)
	if !on {
		t.Fatal("the first acquisition must succeed")
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	start := time.Now()
	if _, on := c.lockMainChat(canceled); on {
		t.Fatal("an already-cancelled context must not take the held lock")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("cancelled lock wait blocked for %v", d)
	}

	deadline, cancelDeadline := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancelDeadline()
	start = time.Now()
	if _, on := c.lockMainChat(deadline); on {
		t.Fatal("a context deadline must not take the held lock")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("deadline lock wait blocked for %v", d)
	}

	release()
	nextRelease, on := c.lockMainChat(ctx)
	if !on {
		t.Fatal("the lock must be acquirable again after the holder releases it")
	}
	nextRelease()
}

// TestKeepManualMainChatReturnsPromptlyUnderContention is the regression for the review P2: while an automatic
// caller holds the lock for model preparation and delivery, the manual adoption path has its own short context and
// must give up waiting promptly instead of blocking well past that deadline.
func TestKeepManualMainChatReturnsPromptlyUnderContention(t *testing.T) {
	c, _, st := newFake(t)
	ctx := t.Context()
	enableMainChat(t, c, st)

	release, on := c.lockMainChat(ctx)
	if !on {
		t.Fatal("the competing automatic caller must hold the lock")
	}
	defer release()

	previous := keepMainChatTimeout
	keepMainChatTimeout = 150 * time.Millisecond
	t.Cleanup(func() { keepMainChatTimeout = previous })

	start := time.Now()
	c.KeepManualMainChat(ctx,
		assistantwire.StartParams{Space: identity.SpaceHealth, Text: "another question"},
		proto.Session{MachineID: "mac", SessionID: "manual"})
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("KeepManualMainChat blocked for %v while the lock was held", d)
	}
}

// TestRouteWorkoutReturnsPromptlyUnderContention checks the automatic routing entry also abandons its wait on a
// short context while the lock is held, rather than piling up behind a long delivery critical section.
func TestRouteWorkoutReturnsPromptlyUnderContention(t *testing.T) {
	c, _, st := newFake(t)
	ctx := t.Context()
	enableMainChat(t, c, st)

	release, on := c.lockMainChat(ctx)
	if !on {
		t.Fatal("the competing caller must hold the lock")
	}
	defer release()

	deadline, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	task := schedule.Task{Space: identity.SpaceHealth, WorkoutID: "report"}

	start := time.Now()
	_, routing, err := c.RouteWorkout(deadline, task, "")
	if d := time.Since(start); d > time.Second {
		t.Fatalf("RouteWorkout blocked for %v while the lock was held", d)
	}
	if err != nil {
		t.Fatalf("a timed-out lock wait degrades to ordinary routing, got error %v", err)
	}
	if routing.UsesOngoingChat() {
		t.Fatal("a waiter that gave up must not carry the ongoing-chat policy")
	}
}
