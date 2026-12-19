package views

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type pageTransitionStore struct {
	*db.DB
	barrier refreshBarrier
}

func (store pageTransitionStore) KeepAssistantPage(ctx context.Context, keep db.AssistantPageKeep) (*db.AssistantPageRow, bool, error) {
	row, changed, err := store.DB.KeepAssistantPage(ctx, keep)
	store.barrier.pause(ctx)
	return row, changed, err
}

func (store pageTransitionStore) PauseAssistantPage(ctx context.Context, id string, pause bool, at time.Time) (*db.AssistantPageRow, bool, error) {
	row, changed, err := store.DB.PauseAssistantPage(ctx, id, pause, at)
	if pause {
		store.barrier.pause(ctx)
	}
	return row, changed, err
}

type offerSlotHost struct {
	slotHost
	armed chan struct{}
}

func (host offerSlotHost) ArmPageRoutine(context.Context, string, string, time.Time) {
	host.armed <- struct{}{}
}

func (host offerSlotHost) ShowInSidebar(context.Context, []string) error { return nil }

func TestPageSlotKeepCommitBarrier(t *testing.T) {
	for _, change := range []string{"revoke", "narrow"} {
		t.Run(change, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			_, host, database := pagesTestService(t)
			id := db.NewAssistantPageID()
			page, err := database.CreateAssistantPage(ctx, db.NewAssistantPage{
				ID: id, Title: "Totals", Icon: "heart", OwnerKind: db.AssistantPageOwnerMain,
				CreatedMachine: "server", CreatedSession: "main-1", OfferView: "view-" + id, At: time.Now(),
				View: json.RawMessage(runPageView), Watch: json.RawMessage(`{"display":"number","question":"Count"}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := database.BindAssistantPageRoutine(ctx, id, "routine", time.Now()); err != nil {
				t.Fatal(err)
			}
			store := pageTransitionStore{database, newRefreshBarrier()}
			host.store = store
			runner := offerSlotHost{slotHost{host, id}, make(chan struct{}, 1)}
			service := New(runner)
			done := make(chan bool, 1)
			go func() {
				request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
				done <- service.applyPageOffer(httptest.NewRecorder(), request, nil, db.AssistantViewActionRow{Key: page.OfferView, Action: PageOfferKeep})
			}()
			waitRefresh(t, ctx, store.barrier.committed)
			grants, err := database.AssistantPageGrants(ctx, id)
			var slots pageSlots
			if err != nil || len(grants) != 1 || json.Unmarshal(grants[0].Slots, &slots) != nil || !slots.Reading || slots.Items["streak"] != "metric" {
				t.Errorf("kept page visible before initial grant: %v", err)
			}
			if change == "revoke" {
				mustPage(t, service, id, wire.UIRequest{Action: revokeAction(t, service, id)})
			} else {
				grantStreak(t, service, id)
			}
			close(store.barrier.resume)
			if waitRefresh(t, ctx, done) {
				t.Fatal("keep refused")
			}
			grants, err = database.AssistantPageGrants(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			slots = pageSlots{}
			if change == "revoke" {
				if len(grants) != 0 || len(runner.armed) != 0 {
					t.Fatal("late keep restored or armed a revoked grant")
				}
			} else if len(grants) != 1 || json.Unmarshal(grants[0].Slots, &slots) != nil || slots.Reading || len(slots.Items) != 1 || slots.Items["streak"] != "metric" {
				t.Fatal("late keep expanded the owner's narrowed grant")
			}
		})
	}
}

func TestPageSlotPauseCommitBarrier(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, runner, database, page := refreshFixture(t)
	store := pageTransitionStore{database, newRefreshBarrier()}
	runner.pagesHost.store = store
	start := func() {
		t.Helper()
		if result := mustPage(t, service, page.ID, wire.UIRequest{Action: "persona.refresh"}); result.Toast != "Checking now…" {
			t.Fatal(result.Toast)
		}
		waitRefresh(t, ctx, runner.ready)
	}
	start()
	done := make(chan error, 1)
	go func() {
		_, err := service.PageUI(ctx, i18n.En, page.ID, wire.UIRequest{Action: "persona.pause", Context: &wire.UIContext{UIVersion: 10}}, "phone")
		done <- err
	}()
	waitRefresh(t, ctx, store.barrier.committed)
	paused, err := database.AssistantPage(ctx, page.ID)
	if err != nil || !paused.Paused || paused.RefreshAskedAt != nil || paused.RefreshID != "" || paused.RefreshDevice != "" {
		t.Error("pause committed a pending mark", err)
	}
	mustPage(t, service, page.ID, wire.UIRequest{Action: "persona.resume"})
	start()
	close(store.barrier.resume)
	if err := waitRefresh(t, ctx, done); err != nil {
		t.Fatal(err)
	}
	waitRefresh(t, ctx, runner.stopped)
	assertSlotWatcher(t, ctx, service, database, page.ID, "phone")
	if err := patchStreak(ctx, service, page.ID, "52"); err != nil {
		t.Fatal(err)
	}
	waitRefresh(t, ctx, runner.stopped)
	requireRefreshRetired(t, service, database, page.ID)
}

func TestPageSlotTerminalStatus(t *testing.T) {
	for _, state := range []string{refreshStateFailed, refreshStateNoReading} {
		for _, action := range []string{"reading", "items", "writer items"} {
			t.Run(state+"/"+action, func(t *testing.T) {
				service, _, database, page := refreshFixture(t)
				ctx := t.Context()
				at := time.Now().UTC().Truncate(time.Microsecond)
				run, _, _ := service.beginPageRefresh(page, at.Add(-time.Hour), nil)
				if !service.finishPageRefresh(ctx, page.ID, run, state, refreshOutcomeFailed, at) {
					t.Fatal("missing terminal state")
				}
				page.ContentAt = at.Add(-time.Microsecond)
				service.PageReadingWritten(ctx, page)
				if status, _, _, _ := service.PageRefreshOf(page.ID); status != state {
					t.Fatal("older write retired a newer terminal state")
				}
				var err error
				switch action {
				case "reading":
					page.ContentAt = at
					service.PageReadingWritten(ctx, page)
				case "items":
					err = patchStreak(ctx, service, page.ID, "52")
				case "writer items":
					_, err = service.pagePatchByWriter(ctx, database, PageCaller{main: true, machine: "server", session: "main-1"},
						pageToolInput{ID: page.ID, Items: json.RawMessage(`[{"type":"metric","key":"streak","label":"Count","value":"52"}]`)})
				}
				if err != nil {
					t.Fatal(err)
				}
				if status, _, _, ok := service.PageRefreshOf(page.ID); ok {
					t.Fatalf("stale terminal state: %s", status)
				}
			})
		}
	}
}

func TestPageSlotPausedMarkExpiry(t *testing.T) {
	service, _, database, page := refreshFixture(t)
	now := time.Now()
	marked, err := database.MarkAssistantPageRefresh(t.Context(), page.ID, "phone", now.Add(-3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	marked.Paused = true
	if state := service.pageRefreshStatusFor(marked, nil, nil, now); state != "" {
		t.Fatal(state)
	}
	requireRefreshRetired(t, service, database, page.ID)
}

type failedSlotHost struct{ refreshSlotHost }

func (host failedSlotHost) RunTaskNow(context.Context, string, time.Time) (proto.Session, error) {
	return proto.Session{}, errors.New("offline")
}

func (host failedSlotHost) BusyTaskRun(context.Context, string, error) (proto.Session, bool) {
	return proto.Session{}, false
}

type timeoutSlotStore struct{ *db.DB }

func (store timeoutSlotStore) WithAssistantPageSlots(context.Context, string, string, func(context.Context, *db.AssistantPageRow, json.RawMessage) error) error {
	return context.DeadlineExceeded
}

func TestPageSlotFailureCleanupFallback(t *testing.T) {
	_, runner, database, page := refreshFixture(t)
	runner.pagesHost.store = timeoutSlotStore{database}
	service := New(failedSlotHost{runner})
	ctx := t.Context()
	request := pageRequest{s: service, st: database, device: "phone", now: time.Now()}
	watch, cancel := context.WithCancel(ctx)
	defer cancel()
	run, _, _ := service.beginPageRefresh(page, request.now, cancel)
	if _, err := request.markPageRefresh(ctx, page, run); err != nil {
		t.Fatal(err)
	}
	service.runPageRefresh(watch, page.ID, page.RoutineID, run, request.now)
	if state, _, _, _ := service.PageRefreshOf(page.ID); state != refreshStateFailed {
		t.Fatal("failed status lost", state)
	}
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshAskedAt != nil || current.RefreshDevice != "" || current.RefreshID != "" {
		t.Fatal("failed run left a pending mark", err)
	}
}

type delayedDiscardStore struct {
	timeoutSlotStore
	barrier refreshBarrier
}

func (store delayedDiscardStore) DiscardAssistantPageRefresh(ctx context.Context, mark *db.AssistantPageRow) error {
	store.barrier.pause(ctx)
	return store.DB.DiscardAssistantPageRefresh(ctx, mark)
}

func TestPageSlotFailureKeepsReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, runner, database, page := refreshFixture(t)
	store := delayedDiscardStore{timeoutSlotStore{database}, newRefreshBarrier()}
	runner.pagesHost.store = store
	service := New(failedSlotHost{runner})
	request := pageRequest{s: service, st: database, device: "phone", now: time.Now()}
	start := func() int64 {
		t.Helper()
		run, busy, _ := service.beginPageRefresh(page, request.now, nil)
		if run == 0 || busy {
			t.Fatal("refresh blocked")
		}
		if _, err := request.markPageRefresh(ctx, page, run); err != nil {
			t.Fatal(err)
		}
		return run
	}
	first := start()
	done := make(chan struct{})
	go func() {
		service.runPageRefresh(ctx, page.ID, page.RoutineID, first, request.now)
		close(done)
	}()
	waitRefresh(t, ctx, store.barrier.committed)
	next := start()
	close(store.barrier.resume)
	waitRefresh(t, ctx, done)
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil || service.pages.events.refresh.runForWrite(current) != next {
		t.Fatal("late fallback erased the replacement", err)
	}
}
