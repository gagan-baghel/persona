package onboarding

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// gatedUpdateStore makes one Complete wait before it enters the real row-lock update. Start uses the underlying store
// directly and therefore commits while Complete is waiting. The service clocks deliberately run in opposite order.
type gatedUpdateStore struct {
	Store
	entered chan struct{}
	release chan struct{}
}

func (s *gatedUpdateStore) UpdateSetting(ctx context.Context, key string,
	edit func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	close(s.entered)
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return s.Store.UpdateSetting(ctx, key, edit)
}

func (s *memoryStore) setFeatureForTest(enabled bool) {
	raw := json.RawMessage(`false`)
	if enabled {
		raw = json.RawMessage(`true`)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[FeatureSetting] = raw
}

func (s *memoryStore) rawForTest(key string) json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.RawMessage(bytes.Clone(s.values[key]))
}

func TestWaitingCompleteCannotBackdateStart(t *testing.T) {
	store := newMemoryStore(true)
	owner := assistantwire.OnboardingOwnerID("owner-a")
	gate := &gatedUpdateStore{Store: store, entered: make(chan struct{}), release: make(chan struct{})}
	waiting := newFixtureService(gate)
	startedAt := fixtureNow.Add(5 * time.Minute)
	starting := newFixtureService(store)
	starting.now = func() time.Time { return startedAt }

	type completeResult struct {
		reply assistantwire.OnboardingReply
		err   error
	}
	result := make(chan completeResult, 1)
	go func() {
		reply, err := waiting.Complete(t.Context(), owner, assistantwire.OnboardingStepRequest{
			DeviceID: "device-laptop", ReceiptID: "receipt-computer", StepID: assistantwire.OnboardingStepComputer,
		})
		result <- completeResult{reply: reply, err: err}
	}()

	select {
	case <-gate.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Complete did not reach the controlled update wait")
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate.release) }) }
	defer release()

	// On the old code, waiting already read fixtureNow before this Start committed startedAt. It then wrote that older
	// time after the lock wait, leaving UpdatedAt before StartedAt and making every later Resume reject the record.
	startForTest(t, starting, owner)
	release()
	var completed completeResult
	select {
	case completed = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("Complete did not finish after the controlled wait")
	}
	if completed.err != nil {
		t.Fatalf("Complete after Start: %v", completed.err)
	}
	if completed.reply.State.StartedAt.Equal(startedAt) == false ||
		completed.reply.State.UpdatedAt.Equal(startedAt) == false || completed.reply.Receipt == nil ||
		!completed.reply.Receipt.CreatedAt.Equal(startedAt) {
		t.Fatalf("waiting Complete backdated the record: %+v", completed.reply)
	}

	// Both the live service and a rebuilt service with a copied durable store must accept the committed record at once.
	for _, service := range []*Service{starting, newFixtureService(store.reopen())} {
		reply, err := service.Resume(t.Context(), owner)
		if err != nil {
			t.Fatalf("Resume after ordered lock release: %v", err)
		}
		if reply.State.NextStepID != assistantwire.OnboardingStepClaude || !reply.State.UpdatedAt.Equal(startedAt) {
			t.Fatalf("Resume lost the committed progress: %+v", reply.State)
		}
	}
}

func TestMutationClockCannotBackdateExistingProgress(t *testing.T) {
	store := newMemoryStore(true)
	owner := assistantwire.OnboardingOwnerID("owner-a")
	starting := newFixtureService(store)
	startForTest(t, starting, owner)

	progressAt := fixtureNow.Add(5 * time.Minute)
	first := newFixtureService(store)
	first.now = func() time.Time { return progressAt }
	completeForTest(t, first, owner, assistantwire.OnboardingStepComputer, "receipt-computer")

	// Reopen with an older clock. The next step may reuse the last committed instant, but may never move it backward.
	restarted := newFixtureService(store.reopen())
	reply := completeForTest(t, restarted, owner, assistantwire.OnboardingStepClaude, "receipt-claude")
	if !reply.State.StartedAt.Equal(fixtureNow) || !reply.State.UpdatedAt.Equal(progressAt) ||
		reply.Receipt == nil || !reply.Receipt.CreatedAt.Equal(progressAt) {
		t.Fatalf("an old clock moved existing progress backward: %+v", reply)
	}
	if _, err := restarted.Resume(t.Context(), owner); err != nil {
		t.Fatalf("Resume after monotonic clamp: %v", err)
	}
}

func TestDisabledFeaturePreservesExistingProgress(t *testing.T) {
	store := newMemoryStore(true)
	service := newFixtureService(store)
	owner := assistantwire.OnboardingOwnerID("owner-a")
	startForTest(t, service, owner)
	completeForTest(t, service, owner, assistantwire.OnboardingStepComputer, "receipt-computer")
	before := store.rawForTest(stateKey(owner))
	if len(before) == 0 {
		t.Fatal("test setup did not persist onboarding progress")
	}

	// Explicit false is different from deleting the setting. It hides progress without deleting or rewriting the record.
	store.setFeatureForTest(false)
	disabled, err := service.Resume(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.State.Enabled || disabled.State.Status != assistantwire.OnboardingNotStarted {
		t.Fatalf("Resume did not report the disabled feature: %+v", disabled.State)
	}
	if after := store.rawForTest(stateKey(owner)); !bytes.Equal(after, before) {
		t.Fatalf("disabling changed persisted progress\nbefore: %s\nafter:  %s", before, after)
	}
	if got := store.writeCount(); got != 2 {
		t.Fatalf("disabled Resume changed the write count to %d", got)
	}

	store.setFeatureForTest(true)
	resumed, err := service.Resume(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	if !resumed.State.Enabled || resumed.State.NextStepID != assistantwire.OnboardingStepClaude {
		t.Fatalf("re-enabled feature lost existing progress: %+v", resumed.State)
	}
}
