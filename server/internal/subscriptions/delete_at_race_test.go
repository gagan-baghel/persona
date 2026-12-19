package subscriptions

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// beforeUpdateStore invokes a one-shot hook right before the next
// UpdateSubscription call so a concurrent write can land between
// DeleteAt's initial GetSubscription read and switchOff's CAS write.
type beforeUpdateStore struct {
	*MemStore
	mu     sync.Mutex
	hook   func(context.Context) error
	called bool
}

func (s *beforeUpdateStore) UpdateSubscription(ctx context.Context, sub Subscription, prev int64) (bool, error) {
	s.mu.Lock()
	var fn func(context.Context) error
	if s.hook != nil && !s.called {
		s.called = true
		fn = s.hook
	}
	s.mu.Unlock()
	if fn != nil {
		if err := fn(ctx); err != nil {
			return false, err
		}
	}
	return s.MemStore.UpdateSubscription(ctx, sub, prev)
}

func TestDeleteAtConflictsOnConcurrentUpdateDuringSwitchOff(t *testing.T) {
	cases := []struct {
		name      string
		patch     func(rev int64) Patch
		wantLabel string
		wantInbox bool
	}{
		{
			name: "concurrent_update_keeps_destinations_on",
			patch: func(rev int64) Patch {
				return Patch{Revision: rev, Label: ptr("Renamed concurrently")}
			},
			wantLabel: "Renamed concurrently",
			wantInbox: true,
		},
		{
			name: "concurrent_update_switches_destinations_off",
			patch: func(rev int64) Patch {
				return Patch{Revision: rev, Label: ptr("Paused concurrently"), ToInbox: ptr(false)}
			},
			wantLabel: "Paused concurrently",
			wantInbox: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			sub := e.turnOn(e.create(itemsRecipe()))

			var (
				forgot  []Subscription
				updated Subscription
			)
			store := &beforeUpdateStore{
				MemStore: e.store,
				hook: func(ctx context.Context) error {
					var err error
					updated, err = e.svc.Update(ctx, sub.ID, tc.patch(sub.Revision), Actor{ID: "device:laptop"})
					return err
				},
			}
			svc := New(Options{
				Store:      store,
				Connectors: e.conns,
				Clock:      e.clock,
				Location:   func() *time.Location { return time.UTC },
				Forget: func(_ context.Context, s Subscription) error {
					forgot = append(forgot, s)
					return nil
				},
			})

			err := svc.DeleteAt(e.ctx, sub.ID, sub.Revision, true, Actor{ID: "device:phone"})
			if codeOf(err) != CodeConflict {
				t.Fatalf("DeleteAt error = %v, want %s", err, CodeConflict)
			}
			var se *Error
			if !errors.As(err, &se) || se.Current == nil || se.Current.Revision != updated.Revision {
				t.Fatalf("conflict error Current = %+v, want revision %d", se, updated.Revision)
			}
			if len(forgot) != 0 {
				t.Fatalf("conflicting DeleteAt forgot destination data: %+v", forgot)
			}
			got := e.get(sub.ID)
			if got.Revision != updated.Revision || got.Label != tc.wantLabel || got.ToInbox != tc.wantInbox {
				t.Fatalf("conflicting DeleteAt mutated subscription: got %+v, want rev=%d label=%q toInbox=%v",
					got, updated.Revision, tc.wantLabel, tc.wantInbox)
			}
		})
	}
}

func TestDeleteStillRetriesSwitchOffUnderConcurrentUpdate(t *testing.T) {
	e := newEnv(t)
	sub := e.turnOn(e.create(itemsRecipe()))

	var forgot []Subscription
	store := &beforeUpdateStore{
		MemStore: e.store,
		hook: func(ctx context.Context) error {
			_, err := e.svc.Update(ctx, sub.ID, Patch{Revision: sub.Revision, Label: ptr("Concurrent edit")}, Actor{ID: "device:laptop"})
			return err
		},
	}
	svc := New(Options{
		Store:      store,
		Connectors: e.conns,
		Clock:      e.clock,
		Location:   func() *time.Location { return time.UTC },
		Forget: func(_ context.Context, s Subscription) error {
			forgot = append(forgot, s)
			return nil
		},
	})

	if err := svc.Delete(e.ctx, sub.ID, true, Actor{ID: "device:phone"}); err != nil {
		t.Fatalf("unconditional Delete: %v", err)
	}
	if len(forgot) != 1 || forgot[0].ToInbox || forgot[0].ToKB {
		t.Fatalf("unconditional Delete did not switch off before forgetting: %+v", forgot)
	}
	if _, _, err := e.svc.Get(e.ctx, sub.ID); codeOf(err) != CodeNotFound {
		t.Fatalf("unconditional Delete left subscription: %v", err)
	}
}
