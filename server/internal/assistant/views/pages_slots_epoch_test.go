package views

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
)

func rebindSameRoutine(t *testing.T, database *db.DB, page *db.AssistantPageRow) {
	t.Helper()
	ctx := t.Context()
	if _, former, err := database.UnbindAssistantPageRoutine(ctx, page.ID, page.UpdatedAt); err != nil || former != page.RoutineID {
		t.Fatal("unbind", err)
	}
	if next, changed, err := database.BindAssistantPageRoutineWithGrant(ctx, page.ID, page.RoutineID, page.UpdatedAt, "owner"); err != nil || !changed || next.RoutineEpoch != page.RoutineEpoch+1 {
		t.Fatal("rebind", err)
	}
}

func TestPageSlotSameBindingGrant(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, runner, database, page := refreshFixture(t)
	old, err := database.AssistantPage(ctx, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	request := pageRequest{s: service, st: database, device: "phone", l: i18n.En, version: 10, loc: time.UTC, now: time.Now(),
		state: PageState{Form: "slots", V: old.Version}}
	choice := slotChoiceID(old, pageSlots{Reading: true})
	rebindSameRoutine(t, database, old)
	grantStreak(t, service, page.ID)
	_, err = request.pageSlotAction(ctx, old, "persona.slot", choice)
	var refusal *extmgr.PagesError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusConflict || refusal.Code != "stale" {
		t.Fatal("old grant replaced the new scope", err)
	}
	release, err := service.pages.events.refresh.lockSlotChange(ctx, old.ID, pageBinding(old), true)
	if err != nil {
		t.Fatal(err)
	}
	defer release(false)
	if result := mustPage(t, service, page.ID, wire.UIRequest{Action: "persona.refresh"}); result.Toast != "Checking now…" {
		t.Fatal(result.Toast)
	}
	waitRefresh(t, ctx, runner.ready)
	release(true)
	service.PageRoutineUnbound(old.ID, old.RoutineID, old.RoutineEpoch)
	assertSlotWatcher(t, ctx, service, database, page.ID, "phone")
	if err := patchStreak(ctx, service, page.ID, "22"); err != nil {
		t.Fatal("replacement display slot lost", err)
	}
	waitRefresh(t, ctx, runner.stopped)
}

func TestPageSlotSameBindingRevoke(t *testing.T) {
	for _, order := range []string{"before read", "after read"} {
		t.Run(order, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			service, runner, database, page := refreshFixture(t)
			old := revokeAction(t, service, page.ID)
			store := slotSnapshotStore{database, newRefreshBarrier()}
			done := make(chan error, 1)
			if order == "after read" {
				request := pageRequest{s: service, st: store, l: i18n.En, version: 10, loc: time.UTC, now: time.Now(), in: wire.UIRequest{Action: old}}
				go func() {
					_, err := request.page(ctx, page.ID)
					done <- err
				}()
				waitRefresh(t, ctx, store.barrier.committed)
			}
			rebindSameRoutine(t, database, page)
			grantStreak(t, service, page.ID)
			currentAction := revokeAction(t, service, page.ID)
			if old == currentAction {
				t.Error("reused the unbound menu action")
			}
			if _, changed, err := database.BindAssistantPageRoutine(ctx, page.ID, page.RoutineID, time.Now()); err != nil || changed || revokeAction(t, service, page.ID) != currentAction {
				t.Fatal("idempotent bind invalidated the menu", err)
			}
			mustPage(t, service, page.ID, wire.UIRequest{Action: "persona.refresh"})
			waitRefresh(t, ctx, runner.ready)
			before, err := database.AssistantPage(ctx, page.ID)
			if err != nil {
				t.Fatal(err)
			}
			close(store.barrier.resume)
			if order == "before read" {
				_, err := pagesUI(t, service, page.ID, wire.UIRequest{Action: old})
				done <- err
			}
			var refusal *extmgr.PagesError
			if err := waitRefresh(t, ctx, done); !errors.As(err, &refusal) || refusal.Status != http.StatusConflict || refusal.Code != "stale" {
				t.Errorf("late revoke should be stale: %v", err)
			}
			assertSlotWatcher(t, ctx, service, database, page.ID, "phone")
			after, err := database.AssistantPage(ctx, page.ID)
			if err != nil || before.RefreshID == "" || after.RefreshID != before.RefreshID {
				t.Fatal("late revoke changed the new mark", err)
			}
			if err := patchStreak(ctx, service, page.ID, "22"); err != nil {
				t.Fatal("replacement grant lost", err)
			}
			waitRefresh(t, ctx, runner.stopped)
			mustPage(t, service, page.ID, wire.UIRequest{Action: currentAction})
			if ok, err := database.HasAssistantPageDataGrant(ctx, page.ID, db.AssistantPageGrantRoutine, page.RoutineID); err != nil || ok {
				t.Fatal("current action failed to revoke", err)
			}
		})
	}
}

func TestPageSlotSameBindingWatcher(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, runner, database, old := refreshFixture(t)
	store := blockedRefreshStore{database, make(chan struct{}), make(chan struct{})}
	request := pageRequest{s: service, st: store, device: "old", l: i18n.En, version: 10, loc: time.UTC, now: time.Now()}
	done := make(chan error, 1)
	go func() {
		_, err := request.pageRefresh(ctx, old)
		done <- err
	}()
	waitRefresh(t, ctx, store.entered)
	rebindSameRoutine(t, database, old)
	close(store.release)
	if err := waitRefresh(t, ctx, done); !errors.Is(err, db.ErrPageSlotDenied) {
		t.Fatal("old request claimed the new binding", err)
	}
	requireRefreshRetired(t, service, database, old.ID)
	waitRefresh(t, ctx, runner.ready)
	assertSlotWatcher(t, ctx, service, database, old.ID, "phone")
}

func TestPageSlotAlertUpdateClock(t *testing.T) {
	ctx := t.Context()
	service, _, database, page := refreshFixture(t)
	earlier := page.ContentAt.Add(-time.Second)
	if err := patchStreak(ctx, service, page.ID, "44"); err != nil {
		t.Fatal(err)
	}
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	check := func(row *db.AssistantPageRow, err error) {
		t.Helper()
		if err != nil || !row.UpdatedAt.Equal(current.UpdatedAt) || !row.ContentAt.Equal(current.ContentAt) || row.UpdatedAt.Before(row.ContentAt) {
			t.Error("late alert moved the page clock backwards", err)
		}
	}
	row, _, err := database.SetAssistantPageAlert(ctx, page.ID, true, earlier)
	check(row, err)
	check(database.RecordAssistantPageAlertState(ctx, page.ID, false, nil, earlier))
	row, pushed, err := database.EvaluateAssistantPageAlert(ctx, page.ID, true, 0, earlier)
	check(row, err)
	if !pushed || row.Alert.PushedAt == nil || !row.Alert.PushedAt.Equal(earlier) {
		t.Fatal("alert event time changed")
	}
}
