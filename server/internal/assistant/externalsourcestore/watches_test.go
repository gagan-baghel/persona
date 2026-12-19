package externalsourcestore_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/externalsourcestore"
	w "github.com/nwverse/persona/server/internal/assistantwire"
)

func TestExternalWatchCRUDAndAtMostOnceClaim(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)

	mailRef := ref{Provider: "mail", Channel: "work"}
	standing, err := d.CreateExternalWatch(ctx, "watch_standing", w.ExternalWatchInput{
		Title:       "Alice mail",
		ExternalRef: mailRef,
		PreFilter:   w.ExternalPreFilter{Senders: []string{"alice@example.com"}},
		OnMatch:     w.ExternalWatchActionNotify,
		MachineID:   "server",
		SessionID:   "main",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if standing.Status != w.ExternalWatchActive || standing.OneShot {
		t.Fatalf("unexpected standing watch: %+v", standing)
	}

	// Paired binding exists and lookup finds it, while ConfiguredExternalRefs stays empty (watch-only).
	if configured, err := d.ConfiguredExternalRefs(ctx, []ref{mailRef}); err != nil || len(configured) != 0 {
		t.Fatalf("watch-only ref must not count as scoped ConfiguredExternalRefs: %+v, %v", configured, err)
	}
	scoped, watched, err := d.ExternalInboxCaptureRefs(ctx, []ref{mailRef})
	if err != nil || len(scoped) != 0 || len(watched) != 1 || watched[0] != mailRef {
		t.Fatalf("capture refs = (%+v, %+v), %v", scoped, watched, err)
	}

	// Concurrent claims for the same (watch, event_key) succeed at most once.
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, claimed, err := d.ClaimExternalWatchHit(ctx, standing.ID, "ev-dup", now)
			if err != nil {
				t.Errorf("claim error: %v", err)
				return
			}
			if claimed {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("concurrent duplicate claims won %d times, want 1", wins.Load())
	}

	// One-shot watch racing two distinct events fires only once and transitions to completed.
	oneShot, err := d.CreateExternalWatch(ctx, "watch_once", w.ExternalWatchInput{
		Title:       "One-shot",
		ExternalRef: mailRef,
		PreFilter:   w.ExternalPreFilter{Keywords: []string{"urgent"}},
		OnMatch:     w.ExternalWatchActionWake,
		OneShot:     true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	var oneShotWins atomic.Int32
	for _, key := range []string{"ev-a", "ev-b", "ev-c", "ev-d"} {
		wg.Go(func() {
			_, claimed, err := d.ClaimExternalWatchHit(ctx, oneShot.ID, key, now)
			if err != nil {
				t.Errorf("one-shot claim error: %v", err)
				return
			}
			if claimed {
				oneShotWins.Add(1)
			}
		})
	}
	wg.Wait()
	if oneShotWins.Load() != 1 {
		t.Fatalf("one-shot concurrent claims won %d times, want 1", oneShotWins.Load())
	}
	after, found, err := d.ExternalWatch(ctx, oneShot.ID)
	if err != nil || !found || after.Status != w.ExternalWatchCompleted || after.TriggerCount != 1 {
		t.Fatalf("one-shot final state: %+v, found=%t, err=%v", after, found, err)
	}

	// Pause stops capture; resume re-enables; delete cascades.
	paused, err := d.SetExternalWatchStatus(ctx, standing.ID, w.ExternalWatchPaused, now)
	if err != nil || paused.Status != w.ExternalWatchPaused {
		t.Fatalf("pause: %+v, %v", paused, err)
	}
	_, watched, err = d.ExternalInboxCaptureRefs(ctx, []ref{mailRef})
	if err != nil || len(watched) != 0 {
		t.Fatalf("paused+completed watches should not appear in watched refs: %+v, %v", watched, err)
	}
	if err := d.DeleteExternalWatch(ctx, standing.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteExternalWatch(ctx, standing.ID); !errors.Is(err, externalsourcestore.ErrWatchNotFound) {
		t.Fatalf("deleting missing watch: %v", err)
	}
}

func TestExternalWatchOnlyEventAllowsLegacyForwardClaim(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC()
	ev := w.ExternalInboxEvent{
		Key:       "watch_only_legacy_coexist",
		Ref:       ref{Provider: "github", Container: node{Kind: "repository", ID: "example/repo"}},
		EventID:   "comment:901",
		WatchOnly: true,
	}
	if err := d.SaveExternalInboxItems(ctx, nil, []w.ExternalInboxEvent{ev}, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.ClaimLegacyExternalInbox(ctx, []w.ExternalInboxEvent{ev}, "legacy_owner_1", now); err != nil || !ok {
		t.Fatalf("legacy claim on watch_only event = (%t, %v), want (true, nil)", ok, err)
	}
	if ok, err := d.ClaimLegacyExternalInbox(ctx, []w.ExternalInboxEvent{ev}, "legacy_owner_2", now); err != nil || ok {
		t.Fatalf("second legacy owner on claimed event = (%t, %v), want (false, nil)", ok, err)
	}
	if err := d.SaveExternalInboxProgress(ctx, ev.Key, now, nil, true); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.ClaimLegacyExternalInbox(ctx, []w.ExternalInboxEvent{ev}, "legacy_owner_1", now); err != nil || !ok {
		t.Fatalf("original legacy owner retry after watch completion = (%t, %v), want (true, nil)", ok, err)
	}
}

func TestExternalWatchReleaseRestoresOneShotAndAllowsRetry(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)

	mailRef := ref{Provider: "mail", Channel: "work"}
	oneShot, err := d.CreateExternalWatch(ctx, "watch_release_once", w.ExternalWatchInput{
		Title:       "Retry one-shot",
		ExternalRef: mailRef,
		OnMatch:     w.ExternalWatchActionNotify,
		OneShot:     true,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := d.ClaimExternalWatchHit(ctx, oneShot.ID, "ev-1", now)
	if err != nil || !ok || claimed.Status != w.ExternalWatchCompleted || claimed.TriggerCount != 1 {
		t.Fatalf("initial claim: %+v ok=%v err=%v", claimed, ok, err)
	}
	if err := d.ReleaseExternalWatchHit(ctx, oneShot.ID, "ev-1", now.Add(time.Second)); err != nil {
		t.Fatalf("release: %v", err)
	}
	// Releasing an already-released key must be an idempotent no-op.
	if err := d.ReleaseExternalWatchHit(ctx, oneShot.ID, "ev-1", now.Add(2*time.Second)); err != nil {
		t.Fatalf("second release: %v", err)
	}
	restored, found, err := d.ExternalWatch(ctx, oneShot.ID)
	if err != nil || !found || restored.Status != w.ExternalWatchActive || restored.TriggerCount != 0 {
		t.Fatalf("restored watch = %+v found=%v err=%v", restored, found, err)
	}
	_, watched, err := d.ExternalInboxCaptureRefs(ctx, []ref{mailRef})
	if err != nil || len(watched) != 1 || watched[0] != mailRef {
		t.Fatalf("binding not re-enabled after release: %+v err=%v", watched, err)
	}
	retried, ok, err := d.ClaimExternalWatchHit(ctx, oneShot.ID, "ev-1", now.Add(3*time.Second))
	if err != nil || !ok || retried.Status != w.ExternalWatchCompleted || retried.TriggerCount != 1 {
		t.Fatalf("retry claim failed: %+v ok=%v err=%v", retried, ok, err)
	}
}

func TestListAllExternalWatchesAcrossSpaces(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	base := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)

	mainWatch, err := d.CreateExternalWatch(ctx, "watch_all_main", w.ExternalWatchInput{
		Title:       "Main mail",
		ExternalRef: ref{Provider: "mail", Channel: "work"},
		OnMatch:     w.ExternalWatchActionNotify,
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteExternalWatch(t.Context(), mainWatch.ID) })
	spaceWatch, err := d.CreateExternalWatch(ctx, "watch_all_space", w.ExternalWatchInput{
		Title:       "Health watch",
		ExternalRef: ref{Provider: "subscription", Container: node{Kind: "source", ID: "sub_1"}},
		OnMatch:     w.ExternalWatchActionWake,
		Space:       "health",
	}, base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteExternalWatch(t.Context(), spaceWatch.ID) })
	if _, err := d.SetExternalWatchStatus(ctx, mainWatch.ID, w.ExternalWatchPaused, base.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	all, err := d.ListAllExternalWatches(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	spaceIdx, mainIdx := -1, -1
	for i, item := range all {
		switch item.ID {
		case spaceWatch.ID:
			spaceIdx = i
		case mainWatch.ID:
			mainIdx = i
		}
	}
	if spaceIdx < 0 || mainIdx < 0 || spaceIdx >= mainIdx {
		t.Fatalf("ListAllExternalWatches missing or misordered: spaceIdx=%d mainIdx=%d all=%+v", spaceIdx, mainIdx, all)
	}

	pausedOnly, err := d.ListAllExternalWatches(ctx, w.ExternalWatchPaused)
	if err != nil {
		t.Fatal(err)
	}
	foundMain := false
	for _, item := range pausedOnly {
		if item.ID == spaceWatch.ID {
			t.Fatalf("active watch returned in paused filter: %+v", pausedOnly)
		}
		if item.ID == mainWatch.ID {
			foundMain = true
		}
	}
	if !foundMain {
		t.Fatalf("ListAllExternalWatches paused missing %s: %+v", mainWatch.ID, pausedOnly)
	}
}
