package onboarding

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

var fixtureNow = time.Date(2026, time.December, 15, 8, 0, 0, 0, time.UTC)

type memoryStore struct {
	mu     sync.Mutex
	values map[string]json.RawMessage
	writes int
}

func newMemoryStore(enabled bool) *memoryStore {
	store := &memoryStore{values: map[string]json.RawMessage{}}
	if enabled {
		store.values[FeatureSetting] = json.RawMessage(`true`)
	}
	return store
}

func (s *memoryStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.mu.Lock()
	raw, found := slices.Clone(s.values[key]), false
	if s.values[key] != nil {
		found = true
	}
	s.mu.Unlock()
	if !found {
		return false, nil
	}
	if target, ok := out.(*json.RawMessage); ok {
		*target = raw
		return true, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (s *memoryStore) UpdateSetting(ctx context.Context, key string,
	edit func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current := slices.Clone(s.values[key])
	next, err := edit(slices.Clone(current))
	if err != nil || next == nil {
		return current, err
	}
	s.values[key] = slices.Clone(next)
	if key != FeatureSetting {
		s.writes++
	}
	return slices.Clone(next), nil
}

func (s *memoryStore) writeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writes
}

// reopen retains only serialized values, not any Service or in-memory domain object.
func (s *memoryStore) reopen() *memoryStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := &memoryStore{values: make(map[string]json.RawMessage, len(s.values)), writes: s.writes}
	for key, value := range s.values {
		next.values[key] = slices.Clone(value)
	}
	return next
}

func newFixtureService(store Store) *Service {
	service := New(store)
	service.now = func() time.Time { return fixtureNow }
	return service
}

func startForTest(t *testing.T, service *Service, owner assistantwire.OnboardingOwnerID) {
	t.Helper()
	reply, err := service.Start(t.Context(), owner, assistantwire.OnboardingStartRequest{
		DeviceID: "device-phone", ReceiptID: "receipt-start",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if reply.Duplicate || reply.Receipt == nil || reply.State.NextStepID != assistantwire.OnboardingStepComputer {
		t.Fatalf("unexpected Start reply: %+v", reply)
	}
}

func completeForTest(t *testing.T, service *Service, owner assistantwire.OnboardingOwnerID,
	step assistantwire.OnboardingStepID, receipt assistantwire.OnboardingReceiptID) assistantwire.OnboardingReply {
	t.Helper()
	reply, err := service.Complete(t.Context(), owner, assistantwire.OnboardingStepRequest{
		DeviceID: "device-phone", ReceiptID: receipt, StepID: step,
	})
	if err != nil {
		t.Fatalf("Complete %s: %v", step, err)
	}
	return reply
}
