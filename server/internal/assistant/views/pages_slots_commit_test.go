package views

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extmgr"
)

type failedRoutineHost struct {
	refreshSlotHost
	failedAt time.Time
}

func (host failedRoutineHost) PageRoutineTimes(context.Context, string) (time.Time, time.Time, time.Time, bool) {
	return host.failedAt, time.Time{}, host.failedAt, true
}

func markedSlotRun(t *testing.T, service *Component, database *db.DB, page *db.AssistantPageRow) (int64, *db.AssistantPageRow) {
	t.Helper()
	request := pageRequest{s: service, st: database, device: "phone", now: time.Now()}
	run, _, _ := service.beginPageRefresh(page, request.now, nil)
	mark, err := request.markPageRefresh(t.Context(), page, run)
	if err != nil {
		t.Fatal(err)
	}
	return run, mark
}

func TestPageSlotReopenAfterBlockedWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, runner, database, page := refreshFixture(t)
	run, mark := markedSlotRun(t, service, database, page)
	write := writerBehindClear(t, ctx, service, database, mark)
	failed := failedRoutineHost{runner, time.Now()}
	if !service.finishPageRefresh(ctx, page.ID, run, refreshStateFailed, refreshOutcomeFailed, failed.failedAt) {
		t.Fatal("missing failure")
	}
	write()
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.ContentAt.Before(failed.failedAt) || current.UpdatedAt.Before(current.ContentAt) {
		t.Error("write predates the failure it superseded")
	}
	view := mustPage(t, New(failed), page.ID, wire.UIRequest{}).View
	if pageItem(view, "persona.status").Type != "" || pageItem(view, "persona.retry").Action != nil {
		t.Error("reopening restored the old failure")
	}
}

func writeSlotReading(ctx context.Context, service *Component, store PageStore, id string, combined bool) error {
	input := pageToolInput{ID: id, Reading: json.RawMessage(`{"value":1}`)}
	if combined {
		input.Items = json.RawMessage(`[{"type":"metric","key":"streak","label":"Count","value":"17"}]`)
	}
	_, err := service.pagePatchByWriter(ctx, store, PageCaller{main: true, machine: "server", session: "main-1"}, input)
	return err
}

func TestPageSlotWriteBeforeFinish(t *testing.T) {
	for _, kind := range []string{"reading", "combined", "display", "routine reading", "routine combined"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			service, _, database, page := refreshFixture(t)
			if kind == "routine reading" || kind == "routine combined" {
				_, err := database.GrantAssistantPageSlots(ctx, db.AssistantPageGrantRow{
					PageID: page.ID, GranteeKind: db.AssistantPageGrantRoutine, GranteeRef: page.RoutineID,
					GrantedBy: "phone", CreatedAt: time.Now(), Slots: PageJSON(pageSlots{Reading: true, Items: map[string]string{"streak": "metric"}}),
				}, page.Version)
				if err != nil {
					t.Fatal(err)
				}
			}
			run, _ := markedSlotRun(t, service, database, page)
			if _, err := service.clearPageRefreshDB(page.ID, page.RoutineID, run); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "display":
				err = patchStreak(ctx, service, page.ID, "17")
			case "routine reading", "routine combined":
				args := map[string]any{"action": "patch", "id": page.ID, "reading": map[string]int{"value": 1}}
				if kind == "routine combined" {
					args["items"] = []any{map[string]string{"type": "metric", "key": "streak", "label": "Count", "value": "17"}}
				}
				_, err = service.ToolPage(ctx, "server", "slot-run", PageJSON(args))
			default:
				err = writeSlotReading(ctx, service, database, page.ID, kind == "combined")
			}
			if err != nil {
				t.Fatal(err)
			}
			service.finishPageRefresh(ctx, page.ID, run, refreshStateNoReading, refreshOutcomeNoReading, time.Now())
			requireRefreshRetired(t, service, database, page.ID)
		})
	}
}

func TestPageSlotExactMarkAfterFinish(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, _, database, page := refreshFixture(t)
	run, _ := markedSlotRun(t, service, database, page)
	store := readingCommitStore{database, newRefreshBarrier()}
	done := make(chan error, 1)
	go func() { done <- writeSlotReading(ctx, service, store, page.ID, true) }()
	waitRefresh(t, ctx, store.barrier.committed)
	if !service.finishPageRefresh(ctx, page.ID, run, refreshStateFailed, refreshOutcomeFailed, time.Now()) {
		t.Error("missing failure")
	}
	close(store.barrier.resume)
	if err := waitRefresh(t, ctx, done); err != nil {
		t.Fatal(err)
	}
	requireRefreshRetired(t, service, database, page.ID)
}

func revokeAction(t *testing.T, service *Component, id string) string {
	t.Helper()
	menu := mustPage(t, service, id, wire.UIRequest{Action: "persona.slots"}).View
	return pageItem(menu, "persona.revoke").Action.ID
}

func TestPageSlotDelayedRevoke(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, runner, database, page := refreshFixture(t)
	old := revokeAction(t, service, page.ID)
	footer := mustPage(t, service, page.ID, wire.UIRequest{}).View
	if pageItem(footer, "persona.revoke").Action.ID != old {
		t.Fatal("footer and menu disagree")
	}
	if _, err := database.UnbindAssistantPageByRoutine(ctx, page.RoutineID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.BindAssistantPageRoutineWithGrant(ctx, page.ID, "next", time.Now(), "owner"); err != nil {
		t.Fatal(err)
	}
	grantStreak(t, service, page.ID)
	mustPage(t, service, page.ID, wire.UIRequest{Action: "persona.refresh"})
	waitRefresh(t, ctx, runner.ready)
	before, err := database.AssistantPage(ctx, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{old, "persona.revoke", "persona.revoke:", "persona.revoke:invalid"} {
		_, err := pagesUI(t, service, page.ID, wire.UIRequest{Action: action})
		var refusal *extmgr.PagesError
		if !errors.As(err, &refusal) || refusal.Code != "stale" || refusal.Status != http.StatusConflict {
			t.Errorf("accepted stale action %q: %v", action, err)
		}
	}
	assertSlotWatcher(t, ctx, service, database, page.ID, "phone")
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshID != before.RefreshID {
		t.Fatal("stale action changed the mark", err)
	}
	if ok, err := database.HasAssistantPageDataGrant(ctx, page.ID, db.AssistantPageGrantRoutine, "next"); err != nil || !ok {
		t.Fatal("stale action revoked the replacement", err)
	}
	mustPage(t, service, page.ID, wire.UIRequest{Action: revokeAction(t, service, page.ID)})
	waitRefresh(t, ctx, runner.stopped)
}
