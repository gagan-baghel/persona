package externalsourcestore_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/externalsourcestore"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestExternalInboxLegacyClaimsAreAtomicAndKeepTheirOriginalRecipient(t *testing.T) {
	d, next := open(t), open(t)
	ctx, now := t.Context(), time.Now()
	event := func(id string) w.ExternalInboxEvent {
		return w.ExternalInboxEvent{Key: id, Ref: ref{Provider: "github"}, EventID: w.ExternalEventID(id)}
	}
	scoped, unclaimed, legacy := event("scoped"), event("unclaimed"), event("legacy")
	if err := d.SaveExternalInboxItems(ctx, nil, []w.ExternalInboxEvent{scoped}, now); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.SaveExternalInboxProgress(context.Background(), scoped.Key, now, nil, true); err != nil {
			t.Error(err)
		}
	})
	claim := func(events []w.ExternalInboxEvent, owner string, want bool) {
		t.Helper()
		if ok, err := next.ClaimLegacyExternalInbox(ctx, events, owner, now); err != nil || ok != want {
			t.Fatalf("claim for %s: %t, %v, want %t", owner, ok, err, want)
		}
	}
	// A collision on one event must give every other event in the same legacy send back.
	unclaimed.Key = "first"
	claim([]w.ExternalInboxEvent{unclaimed, scoped}, "version_a", false)
	claim([]w.ExternalInboxEvent{unclaimed}, "version_b", true)
	claim([]w.ExternalInboxEvent{legacy}, "version_c", true)
	claim([]w.ExternalInboxEvent{legacy}, "version_c", true)
	claim([]w.ExternalInboxEvent{legacy}, "version_d", false)
	if err := d.SaveExternalInboxItems(ctx, nil, []w.ExternalInboxEvent{legacy}, now); err != nil {
		t.Fatal(err)
	}
	ready, err := d.ReadyExternalInboxEvents(ctx, now, 10)
	if err != nil || len(ready) != 1 || ready[0].Key != scoped.Key {
		t.Fatalf("scoped queue: %+v, %v", ready, err)
	}
}

func TestExternalInboxReceiptsCommitAndDeduplicateAcrossWriters(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now()
	ev := w.ExternalInboxEvent{Key: "event_key", EventID: "comment:12", Ref: ref{Provider: "github"},
		Summary: "Synthetic review"}
	// Malformed JSON still fails the write and rolls back the receipt; \u0000 in string values is now sanitized.
	row := db.InboxRow{ID: "invalid", UpdatedAt: now, Data: []byte(`not json`)}
	if err := d.SaveExternalInboxItems(ctx, []db.InboxRow{row}, []w.ExternalInboxEvent{ev}, now); err == nil {
		t.Fatal("invalid Inbox row committed its receipt")
	}
	if got, err := d.ReadyExternalInboxEvents(ctx, now, 5); err != nil || len(got) != 0 {
		t.Fatalf("partial commit: %+v, %v", got, err)
	}
	next := open(t)
	stores := []interface {
		SaveExternalInboxItems(context.Context, []db.InboxRow, []w.ExternalInboxEvent, time.Time) error
	}{d, next}
	var wg sync.WaitGroup
	errs := make(chan error, len(stores))
	for i, store := range stores {
		wg.Go(func() {
			key := fmt.Sprintf("inbox_%d", i)
			copy := ev
			copy.InboxID = w.ExternalInboxItemID(key)
			row := db.InboxRow{ID: key, UpdatedAt: now, Data: []byte(`{"source":"github"}`)}
			errs <- store.SaveExternalInboxItems(ctx, []db.InboxRow{row}, []w.ExternalInboxEvent{copy}, now)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got, err := next.ReadyExternalInboxEvents(ctx, now, 5); err != nil || len(got) != 1 || got[0].EventID != ev.EventID {
		t.Fatalf("event receipt: %+v, %v", got, err)
	}
	plan := &w.ExternalInboxPlan{Owner: &w.ExternalInboxDelivery{
		Target: w.ExternalInboxTarget{ID: "todo_a", Kind: w.ExternalTargetTodo},
	}}
	if err := next.SaveExternalInboxProgress(ctx, ev.Key, time.Time{}, plan, true); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveExternalInboxItems(ctx, nil, []w.ExternalInboxEvent{ev}, now); err != nil {
		t.Fatal(err)
	}
	if got, err := d.ReadyExternalInboxEvents(ctx, now, 5); err != nil || len(got) != 0 {
		t.Fatalf("a replay re-opened a completed receipt: %+v, %v", got, err)
	}
	if owners, err := d.RecentExternalInboxOwners(ctx, ev.Ref, "other_event"); err != nil || len(owners) != 1 || owners[0].Target != plan.Owner.Target {
		t.Fatalf("a new event cannot find the old owner: %+v, %v", owners, err)
	}
}

func TestExternalInboxReceiptsSurviveRacingWritersOfOneEvent(t *testing.T) {
	stores := [...]*externalsourcestore.Store{open(t).Store, open(t).Store, open(t).Store, open(t).Store}
	ctx, now := t.Context(), time.Now()
	event := func(operation string, round int) w.ExternalInboxEvent {
		id := fmt.Sprintf("receipt_race_%s_%d", operation, round)
		return w.ExternalInboxEvent{Key: id, Ref: ref{Provider: "github"}, EventID: w.ExternalEventID(id)}
	}

	for round := range 25 {
		ev := event("save", round)
		t.Cleanup(func() {
			if err := stores[0].SaveExternalInboxProgress(context.Background(), ev.Key, now, nil, true); err != nil {
				t.Error(err)
			}
		})
		var wg sync.WaitGroup
		var errs [len(stores)]error
		start := make(chan struct{})
		for i, store := range stores {
			id := fmt.Sprintf("%s_inbox_%d", ev.Key, i)
			input := ev
			input.InboxID = w.ExternalInboxItemID(id)
			row := db.InboxRow{ID: id, UpdatedAt: now, Data: []byte(`{"source":"github"}`)}
			wg.Go(func() {
				<-start
				errs[i] = store.SaveExternalInboxItems(ctx, []db.InboxRow{row}, []w.ExternalInboxEvent{input}, now)
			})
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("save round %d writer %d: %v", round, i, err)
			}
		}
	}

	for round := range 25 {
		ev := event("claim", round)
		var wg sync.WaitGroup
		var errs [len(stores)]error
		var claimed [len(stores)]bool
		start := make(chan struct{})
		for i, store := range stores {
			owner := fmt.Sprintf("owner_%d", i)
			wg.Go(func() {
				<-start
				claimed[i], errs[i] = store.ClaimLegacyExternalInbox(ctx, []w.ExternalInboxEvent{ev}, owner, now)
			})
		}
		close(start)
		wg.Wait()
		winners := 0
		for i, err := range errs {
			if err != nil {
				t.Fatalf("claim round %d writer %d: %v", round, i, err)
			}
			if claimed[i] {
				winners++
			}
		}
		if winners != 1 {
			t.Fatalf("claim round %d: got %d winners, want 1", round, winners)
		}
	}
}

func TestExternalInboxSweepExcludesAnOverlappingManager(t *testing.T) {
	first, second := open(t), open(t)
	lease, err := first.AcquireExternalInboxSweepLease(t.Context(), "mgr-1", 2*time.Minute)
	if err != nil || lease == nil {
		t.Fatalf("first manager did not acquire its lease: lease=%v err=%v", lease, err)
	}
	t.Cleanup(func() { _ = first.ReleaseExternalInboxSweepLease(context.Background(), lease) })

	// While first holds the durable lease, second cannot acquire it, yet first holds zero open DB
	// transactions and can freely query the same pool even at MaxConns=1.
	other, err := second.AcquireExternalInboxSweepLease(t.Context(), "mgr-2", 2*time.Minute)
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if other != nil {
		t.Fatalf("overlapping manager acquired sweep lease while first still holds it: %+v", other)
	}
	if err := first.RenewExternalInboxSweepLease(t.Context(), lease, 2*time.Minute); err != nil {
		t.Fatalf("first renew: %v", err)
	}
	if _, err := first.ReadyExternalInboxEvents(t.Context(), time.Now().UTC(), 10); err != nil {
		t.Fatalf("query while holding background lease: %v", err)
	}
	if err := first.ReleaseExternalInboxSweepLease(t.Context(), lease); err != nil {
		t.Fatalf("first release: %v", err)
	}
	next, err := second.AcquireExternalInboxSweepLease(t.Context(), "mgr-2", 2*time.Minute)
	if err != nil || next == nil {
		t.Fatalf("second manager did not acquire lease after release: lease=%v err=%v", next, err)
	}
	if err := second.ReleaseExternalInboxSweepLease(t.Context(), next); err != nil {
		t.Fatalf("second release: %v", err)
	}
}
