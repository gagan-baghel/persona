package assistant

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

type concurrentRevertFakeStore struct {
	mu        sync.Mutex
	item      *db.SettingChangeItem
	claimed   bool
	releases  int
	completes int
	blocked   chan struct{}
}

func (f *concurrentRevertFakeStore) ClaimSettingChangeRevert(_ context.Context, _ string, _ time.Time) (*db.SettingChangeItem, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.item.Status == db.SettingChangeReverted {
		return f.item, true, nil
	}
	if f.claimed {
		if f.blocked != nil {
			f.blocked <- struct{}{}
		}
		return nil, false, db.ErrSettingChangeRevertInProgress
	}
	f.claimed = true
	return f.item, false, nil
}

func (f *concurrentRevertFakeStore) ReleaseSettingChangeRevert(_ context.Context, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claimed = false
	f.releases++
	return nil
}

func (f *concurrentRevertFakeStore) CompleteSettingChangeRevert(_ context.Context, id string, audit db.SettingChangeItem, now time.Time) (*db.SettingChangeItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claimed = false
	f.completes++
	f.item.Status = db.SettingChangeReverted
	f.item.RevertedAt = &now
	f.item.RevertedBy = audit.ID
	return f.item, nil
}

func TestRevertClaimedSettingChangeConcurrentOnlyOnceAndRepeatIdempotent(t *testing.T) {
	now := time.Now().UTC()
	const callers = 8
	store := &concurrentRevertFakeStore{
		item:    &db.SettingChangeItem{ID: "sc_item", Status: db.SettingChangeApplied, Revertible: true},
		blocked: make(chan struct{}, callers),
	}
	var applies atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once
	var wg sync.WaitGroup
	results := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, err := revertClaimedSettingChange(context.Background(), store, "sc_item", now,
				func(context.Context, *db.SettingChangeItem) error {
					applies.Add(1)
					startOnce.Do(func() { close(started) })
					<-release
					return nil
				},
				func(item *db.SettingChangeItem) db.SettingChangeItem {
					return db.SettingChangeItem{ID: "sc_audit", RevertOfID: item.ID}
				})
			results[i] = err
		}(i)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("restore did not start")
	}
	// Wait until every other caller has actually observed the claimed row.
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for i := 1; i < callers; i++ {
		select {
		case <-store.blocked:
		case <-timer.C:
			close(release)
			t.Fatal("timed out waiting for concurrent claimants")
		}
	}
	close(release)
	wg.Wait()
	var success, inProgress int
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, db.ErrSettingChangeRevertInProgress):
			inProgress++
		default:
			t.Fatalf("unexpected revert error: %v", err)
		}
	}
	if success != 1 || inProgress != callers-1 {
		t.Fatalf("success=%d inProgress=%d, want 1/%d (errors=%v)", success, inProgress, callers-1, results)
	}
	if got := applies.Load(); got != 1 {
		t.Fatalf("restore apply calls = %d, want 1", got)
	}
	repeated, already, err := revertClaimedSettingChange(context.Background(), store, "sc_item", now,
		func(context.Context, *db.SettingChangeItem) error {
			t.Fatal("idempotent repeat must not apply again")
			return nil
		}, nil)
	if err != nil || !already || repeated.Status != db.SettingChangeReverted {
		t.Fatalf("repeat = %+v already=%v err=%v", repeated, already, err)
	}
}

func TestSettingChangeJSONEqualityDetectsConcurrentValueChange(t *testing.T) {
	equal, err := equalSettingJSON([]byte(`{"mode":"new","n":2}`), []byte(`{"n":2,"mode":"new"}`))
	if err != nil || !equal {
		t.Fatalf("same JSON = %v, %v", equal, err)
	}
	equal, err = equalSettingJSON([]byte(`{"mode":"later"}`), []byte(`{"mode":"new"}`))
	if err != nil || equal {
		t.Fatalf("changed JSON = %v, %v; want mismatch", equal, err)
	}
}
