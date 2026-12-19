package schedule

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/scheduledrun"
)

// memSettingsCAS is an in-memory Revisioned settings store with compare-and-swap, enough for the delayed-wait
// persistence paths under test. The embedded platform.Store supplies the unused store methods as a nil interface;
// the delayed-wait code only calls Setting/PutSetting/CompareSetting.
type memSettingsCAS struct {
	platform.Store
	mu   sync.Mutex
	docs map[string][]byte
	revs map[string]int64
}

func newMemSettingsCAS() *memSettingsCAS {
	return &memSettingsCAS{docs: map[string][]byte{}, revs: map[string]int64{}}
}

func (m *memSettingsCAS) Setting(_ context.Context, key string, out any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.docs[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (m *memSettingsCAS) PutSetting(_ context.Context, key string, v any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.docs[key] = raw
	m.revs[key]++
	return nil
}

func (m *memSettingsCAS) CompareSetting(_ context.Context, key string, revision int64, v any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revs[key] != revision {
		return false, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	m.docs[key] = raw
	m.revs[key]++
	return true, nil
}

// deferredWakeHost is a schedule.Host fake recording the fanout-wake arming and returning a fixed cap slot.
type deferredWakeHost struct {
	Host
	store  *memSettingsCAS
	mu     sync.Mutex
	armed  []DelayedWait
	slotAt time.Time
}

func (h *deferredWakeHost) Store() platform.Store              { return h.store }
func (h *deferredWakeHost) StoreInstalled() bool               { return true }
func (h *deferredWakeHost) Logf(string, ...any)                {}
func (h *deferredWakeHost) EnsureFanoutLoaded(context.Context) {}
func (h *deferredWakeHost) FanoutSenderWindow(string, time.Time) map[string]time.Time {
	return nil
}
func (h *deferredWakeHost) NextFanoutSlot(_ map[string]time.Time, _ []DelayedWait, _, _ string, _ time.Time, now time.Time) time.Time {
	if !h.slotAt.IsZero() {
		return h.slotAt
	}
	return now.Add(10 * time.Minute)
}
func (h *deferredWakeHost) ArmFanoutWake(w DelayedWait, _ bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.armed = append(h.armed, w)
}
func (h *deferredWakeHost) armedIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.armed))
	for _, w := range h.armed {
		out = append(out, w.ID)
	}
	return out
}

func newDeferredWakeComponent(t *testing.T) (*Component, *deferredWakeHost) {
	t.Helper()
	h := &deferredWakeHost{store: newMemSettingsCAS()}
	return New(h), h
}

func fanoutDocWaits(t *testing.T, c *Component) []DelayedWait {
	t.Helper()
	doc, err := c.ReadDelayedWaits(context.Background())
	if err != nil {
		t.Fatalf("ReadDelayedWaits: %v", err)
	}
	var out []DelayedWait
	for _, w := range doc.Waits {
		if w.Kind == DelayedFanoutWake {
			out = append(out, w)
		}
	}
	return out
}

func TestMarkScheduledDispatchWatchingPersistsBaselineError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  string
	}{
		{name: "previous error", err: "API Error: previous turn"},
		{name: "captured empty error", err: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newDeferredWakeComponent(t)
			w := DelayedWait{ID: "wait-baseline", Kind: DelayedScheduledDispatch, Claim: "claim-baseline", Dispatch: &ScheduledRunDispatch{}}
			if err := c.UpdateDelayedWaits(t.Context(), func(doc *DelayedWaitDoc) (bool, error) {
				doc.Waits = append(doc.Waits, w)
				return true, nil
			}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			run := ScheduleRun{ID: "run-baseline", At: now, Of: now, MachineID: "server", SessionID: "chat-1"}
			baseline := scheduledrun.NewBaseline("old", true, &tc.err)
			if err := c.markScheduledDispatchWatching(t.Context(), w.ID, w.Claim, run, "server", "", false, "", 0, baseline); err != nil {
				t.Fatal(err)
			}
			doc, err := c.ReadDelayedWaits(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(doc.Waits) != 1 || doc.Waits[0].Dispatch == nil || doc.Waits[0].Dispatch.BaselineTurnErrorHash == nil {
				t.Fatalf("persisted dispatch lost baseline error evidence: %+v", doc.Waits)
			}
			want := baseline.PreviousTurnErrorHash()
			if want == nil {
				t.Fatal("test baseline lost its error fingerprint")
			}
			if got := *doc.Waits[0].Dispatch.BaselineTurnErrorHash; got != *want {
				t.Fatalf("persisted baseline error hash = %q, want %q", got, *want)
			} else if tc.err != "" && got == tc.err {
				t.Fatal("persisted the raw turn error instead of its fingerprint")
			}
		})
	}
}

// Schedule layer: one unclaimed wait per (sender, target); an earlier wake_by deadline shortens the shared
// binding in place and marks Replace; a later deadline never extends it; different pairs get separate waits.
func TestPersistDeferredWakeShortensAndSharesBinding(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	c, _ := newDeferredWakeComponent(t)

	first, err := c.PersistDeferredWake(ctx, "main", "lead3", "server", now.Add(4*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || first.Replace {
		t.Fatalf("first binding = %+v, want a fresh non-replace wait", first)
	}
	if !first.At.Equal(now.Add(4*time.Hour)) || first.Fanout == nil || !first.Fanout.NotBefore.Equal(now.Add(4*time.Hour)) {
		t.Fatalf("first deadline binding wrong: At=%v Fanout=%+v", first.At, first.Fanout)
	}

	earlier, err := c.PersistDeferredWake(ctx, "main", "lead3", "server", now.Add(30*time.Minute), now)
	if err != nil {
		t.Fatal(err)
	}
	if earlier.ID != first.ID {
		t.Fatalf("earlier deadline created a new wait %q, want shared binding %q", earlier.ID, first.ID)
	}
	if !earlier.At.Equal(now.Add(30*time.Minute)) || !earlier.Fanout.NotBefore.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("shortened binding = At %v NotBefore %v", earlier.At, earlier.Fanout.NotBefore)
	}
	if !earlier.Replace {
		t.Fatal("shortened binding must carry Replace so the caller re-arms its timer")
	}

	// A later deadline for the same pair keeps the earlier binding.
	later, err := c.PersistDeferredWake(ctx, "main", "lead3", "server", now.Add(5*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if later.ID != first.ID || !later.At.Equal(now.Add(30*time.Minute)) || later.Replace {
		t.Fatalf("later deadline must not extend/replace the earlier binding: %+v", later)
	}

	// A different target gets its own binding.
	other, err := c.PersistDeferredWake(ctx, "main", "lead4", "server", now.Add(2*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if other.ID == first.ID {
		t.Fatal("different target must get a distinct wait")
	}

	waits := fanoutDocWaits(t, c)
	if len(waits) != 2 {
		t.Fatalf("persisted fanout waits = %d, want 2: %+v", len(waits), waits)
	}
	for _, w := range waits {
		if w.Fanout.Target == "lead3" && (!w.At.Equal(now.Add(30*time.Minute)) || !w.Fanout.NotBefore.Equal(now.Add(30*time.Minute))) {
			t.Fatalf("stored lead3 binding not shortened: %+v", w)
		}
	}
}

// Schedule layer: a fanout-cap persistence (zero NotBefore) shortens a far deadline binding to the cap slot
// and clears NotBefore; conversely a deadline after an existing cap slot keeps the cap binding.
func TestPersistDeferredWakeCapSlotIsolation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	t.Run("cap slot shortens deadline binding", func(t *testing.T) {
		c, h := newDeferredWakeComponent(t)
		h.slotAt = now.Add(10 * time.Minute)
		deadline, err := c.PersistDeferredWake(ctx, "main", "lead3", "server", now.Add(4*time.Hour), now)
		if err != nil {
			t.Fatal(err)
		}
		capWake, err := c.PersistDeferredWake(ctx, "main", "lead3", "server", time.Time{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if capWake.ID != deadline.ID {
			t.Fatalf("cap persistence must reuse the pair binding: %q vs %q", capWake.ID, deadline.ID)
		}
		if !capWake.At.Equal(now.Add(10 * time.Minute)) {
			t.Fatalf("cap binding At = %v, want %v", capWake.At, now.Add(10*time.Minute))
		}
		if capWake.Fanout.NotBefore != (time.Time{}) {
			t.Fatalf("cap binding must clear NotBefore, got %v", capWake.Fanout.NotBefore)
		}
		if !capWake.Replace {
			t.Fatal("converted binding must be marked Replace")
		}
	})

	t.Run("later deadline keeps earlier cap slot", func(t *testing.T) {
		c, h := newDeferredWakeComponent(t)
		h.slotAt = now.Add(10 * time.Minute)
		capWake, err := c.PersistFanoutWake(ctx, "main", "lead3", "server", now)
		if err != nil {
			t.Fatal(err)
		}
		if capWake.Fanout.NotBefore != (time.Time{}) {
			t.Fatalf("cap wake must have zero NotBefore: %+v", capWake.Fanout)
		}
		deadline, err := c.PersistDeferredWake(ctx, "main", "lead3", "server", now.Add(4*time.Hour), now)
		if err != nil {
			t.Fatal(err)
		}
		if deadline.ID != capWake.ID || !deadline.At.Equal(now.Add(10*time.Minute)) || deadline.Replace {
			t.Fatalf("deadline after cap slot must keep the cap binding: %+v", deadline)
		}
	})
}

// ReleaseFanoutWakeWait never re-arms a deadline binding before its NotBefore lower bound.
func TestReleaseFanoutWakeWaitRespectsNotBeforeFloor(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	c, _ := newDeferredWakeComponent(t)

	deadlineAt := now.Add(2 * time.Hour)
	w := DelayedWait{
		ID: "fanout_deadline_release", Kind: DelayedFanoutWake, At: deadlineAt, Claim: "token-1",
		Fanout: &fanoutWake{Sender: "main", Target: "lead3", MachineID: "server", NotBefore: deadlineAt},
	}
	if err := c.UpdateDelayedWaits(ctx, func(doc *DelayedWaitDoc) (bool, error) {
		doc.Waits = append(doc.Waits, w)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	nextAt, released, err := c.ReleaseFanoutWakeWait(ctx, w, "token-1", now.Add(time.Minute), false)
	if err != nil || !released {
		t.Fatalf("release = %v %v %v", nextAt, released, err)
	}
	if !nextAt.Equal(deadlineAt) {
		t.Fatalf("released deadline wait at %v, want NotBefore floor %v", nextAt, deadlineAt)
	}
	waits := fanoutDocWaits(t, c)
	if len(waits) != 1 || waits[0].Claim != "" || !waits[0].At.Equal(deadlineAt) {
		t.Fatalf("stored wait after release wrong: %+v", waits)
	}

	// A plain cap wait has no NotBefore floor and takes the requested retry time.
	c2, _ := newDeferredWakeComponent(t)
	capAt := now.Add(time.Minute)
	cap := DelayedWait{
		ID: "fanout_cap_release", Kind: DelayedFanoutWake, At: now.Add(10 * time.Minute), Claim: "token-2",
		Fanout: FanoutWakeFor("main", "lead4", "server"),
	}
	if err := c2.UpdateDelayedWaits(ctx, func(doc *DelayedWaitDoc) (bool, error) {
		doc.Waits = append(doc.Waits, cap)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	nextAt, released, err = c2.ReleaseFanoutWakeWait(ctx, cap, "token-2", capAt, false)
	if err != nil || !released || !nextAt.Equal(capAt) {
		t.Fatalf("cap release = %v %v %v, want %v", nextAt, released, err, capAt)
	}
}

// Recovery contract: RestoreDelayedWaits re-arms every unclaimed fanout wait with its exact
// deadline (including NotBefore), and requeues a claimed fanout wait before arming it, so a manager restart does
// not lose a wake_by deadline.
func TestRestoreDelayedWaitsRearmsDeadlineWaits(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	c, h := newDeferredWakeComponent(t)

	overdue := now.Add(-time.Minute)
	future := now.Add(2 * time.Hour)
	seed := []DelayedWait{
		{ID: "fanout_overdue", Kind: DelayedFanoutWake, At: overdue,
			Fanout: &fanoutWake{Sender: "a", Target: "t1", MachineID: "s", NotBefore: overdue}},
		{ID: "fanout_future", Kind: DelayedFanoutWake, At: future,
			Fanout: &fanoutWake{Sender: "a", Target: "t2", MachineID: "s", NotBefore: future}},
		{ID: "fanout_claimed", Kind: DelayedFanoutWake, At: now.Add(-time.Second), Claim: "dead-manager",
			Fanout: FanoutWakeFor("b", "t3", "s")},
	}
	if err := c.UpdateDelayedWaits(ctx, func(doc *DelayedWaitDoc) (bool, error) {
		doc.Waits = append(doc.Waits, seed...)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}

	if !c.RestoreDelayedWaits(ctx) {
		t.Fatal("RestoreDelayedWaits returned false")
	}
	ids := h.armedIDs()
	want := map[string]bool{"fanout_overdue": false, "fanout_future": false, "fanout_claimed": false}
	for _, id := range ids {
		if _, ok := want[id]; ok {
			want[id] = true
		}
	}
	for id, armed := range want {
		if !armed {
			t.Fatalf("restored wait %s was not armed (armed=%v)", id, ids)
		}
	}

	waits := fanoutDocWaits(t, c)
	byID := map[string]DelayedWait{}
	for _, w := range waits {
		byID[w.ID] = w
	}
	if byID["fanout_claimed"].Claim != "" {
		t.Fatalf("claimed fanout wait was not requeued: %+v", byID["fanout_claimed"])
	}
	if !byID["fanout_future"].At.Equal(future) || !byID["fanout_future"].Fanout.NotBefore.Equal(future) {
		t.Fatalf("future deadline altered across restore: %+v", byID["fanout_future"])
	}
}

// Schedule recovery: re-arming a claimed wait at a later rearmAt must advance Fanout.NotBefore too, so
// keptwatch.NextSlot does not treat the stale near NotBefore as a due cap entry.
func TestReleaseFanoutWakeWaitAdvancesNotBeforeOnRearm(t *testing.T) {
	ctx := context.Background()
	oldNotBefore := time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC) // the just-fired earliest deadline
	rearmAt := time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)      // the next remaining deadline
	c, _ := newDeferredWakeComponent(t)
	w := DelayedWait{
		ID: "fanout_rearm_notbefore", Kind: DelayedFanoutWake, At: oldNotBefore, Claim: "tok-rearm",
		Fanout: &fanoutWake{Sender: "main", Target: "lead3", MachineID: "server", NotBefore: oldNotBefore},
	}
	if err := c.UpdateDelayedWaits(ctx, func(doc *DelayedWaitDoc) (bool, error) {
		doc.Waits = append(doc.Waits, w)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	nextAt, released, err := c.ReleaseFanoutWakeWait(ctx, w, "tok-rearm", rearmAt, false)
	if err != nil || !released || !nextAt.Equal(rearmAt) {
		t.Fatalf("release = %v %v %v, want rearmAt %v", nextAt, released, err, rearmAt)
	}
	waits := fanoutDocWaits(t, c)
	if len(waits) != 1 {
		t.Fatalf("waits = %d", len(waits))
	}
	got := waits[0]
	if got.Claim != "" || !got.At.Equal(rearmAt) || !got.Fanout.NotBefore.Equal(rearmAt) {
		t.Fatalf("rearmed wait not advanced: claim=%q At=%v NotBefore=%v", got.Claim, got.At, got.Fanout.NotBefore)
	}
}

// A PersistDeferredWake call that finds the existing binding already earlier must be a read-only reuse: it returns
// the selected wait with Replace=false and must not bump the CAS document revision.
func TestPersistDeferredWakeNoChangeDoesNotWrite(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	c, h := newDeferredWakeComponent(t)
	first, err := c.PersistDeferredWake(ctx, "main", "lead3", "server", now.Add(4*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	h.store.mu.Lock()
	revAfterFirst := h.store.revs[DelayedWaitsKey]
	h.store.mu.Unlock()
	if revAfterFirst == 0 {
		t.Fatal("first persist should write the CAS document")
	}
	later, err := c.PersistDeferredWake(ctx, "main", "lead3", "server", now.Add(5*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if later.ID != first.ID || later.Replace {
		t.Fatalf("later deadline must reuse the binding without Replace: %+v", later)
	}
	h.store.mu.Lock()
	revAfterNoop := h.store.revs[DelayedWaitsKey]
	h.store.mu.Unlock()
	if revAfterNoop != revAfterFirst {
		t.Fatalf("no-change persist wrote the document: rev %d -> %d", revAfterFirst, revAfterNoop)
	}
}

// The delayed waits' retry delays: a wait that could not be checked or dispatched is tried again 5 s later, one whose
// release, rearm or restore failed 1 s later. A schedule's RetryWait and RecoveryWait, which the root's tests set so as
// not to wait them out, replace them for that schedule alone.
func TestDelayedWaitRetryDelays(t *testing.T) {
	var c Component
	before := time.Now()
	for _, at := range []time.Time{DelayedWaitRetryAt(), c.delayedWaitRetryAt()} {
		if at.Before(before.Add(5*time.Second)) || at.After(time.Now().Add(5*time.Second)) {
			t.Fatalf("a wait is tried again %v from now, want 5s", at.Sub(before))
		}
	}
	if DelayedWaitRecoveryDelay != time.Second || c.RecoveryDelay() != time.Second {
		t.Fatalf("recovery delays %v and %v, want 1s", DelayedWaitRecoveryDelay, c.RecoveryDelay())
	}
	c.sched.RetryWait, c.sched.RecoveryWait = time.Millisecond, 2*time.Millisecond
	if at := c.delayedWaitRetryAt(); at.After(time.Now().Add(time.Millisecond)) || c.RecoveryDelay() != 2*time.Millisecond {
		t.Fatalf("the schedule's own waits: tried again %v from now, recovery %v", time.Until(at), c.RecoveryDelay())
	}
}
