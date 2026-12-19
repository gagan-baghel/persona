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
	"github.com/nwverse/persona/server/internal/i18n"
)

type slotSnapshotStore struct {
	*db.DB
	barrier refreshBarrier
}

func (store slotSnapshotStore) AssistantPage(ctx context.Context, id string) (*db.AssistantPageRow, error) {
	page, err := store.DB.AssistantPage(ctx, id)
	if err == nil && page.RoutineID == "routine" {
		select {
		case <-store.barrier.resume:
		default:
			store.barrier.pause(ctx)
		}
	}
	return page, err
}

func TestPageSlotRevokeAfterRebind(t *testing.T) {
	for _, bind := range []bool{false, true} {
		name := "unbound"
		if bind {
			name = "replacement"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			service, runner, database, page := refreshFixture(t)
			store := slotSnapshotStore{database, newRefreshBarrier()}
			request := pageRequest{s: service, st: store, l: i18n.En, version: 10, loc: time.UTC, now: time.Now(), in: wire.UIRequest{Action: revokeAction(t, service, page.ID)}}
			done := make(chan error, 1)
			go func() {
				_, err := request.page(ctx, page.ID)
				done <- err
			}()
			waitRefresh(t, ctx, store.barrier.committed)
			if _, err := database.UnbindAssistantPageByRoutine(ctx, page.RoutineID, time.Now()); err != nil {
				t.Fatal(err)
			}
			if bind {
				if _, _, err := database.BindAssistantPageRoutineWithGrant(ctx, page.ID, "next", time.Now(), "owner"); err != nil {
					t.Fatal(err)
				}
				grantStreak(t, service, page.ID)
				if result := mustPage(t, service, page.ID, wire.UIRequest{Action: "persona.refresh"}); result.Toast != "Checking now…" {
					t.Fatal(result.Toast)
				}
				waitRefresh(t, ctx, runner.ready)
			}
			before, err := database.AssistantPage(ctx, page.ID)
			if err != nil {
				t.Fatal(err)
			}
			close(store.barrier.resume)
			var refusal *extmgr.PagesError
			if err := waitRefresh(t, ctx, done); !errors.As(err, &refusal) || refusal.Code != "stale" || refusal.Status != http.StatusConflict {
				t.Errorf("stale revoke returned %v", err)
			}
			if !bind {
				return
			}
			assertSlotWatcher(t, ctx, service, database, page.ID, "phone")
			current, err := database.AssistantPage(ctx, page.ID)
			if err != nil || current.RefreshID != before.RefreshID || !current.RefreshAskedAt.Equal(*before.RefreshAskedAt) {
				t.Fatal("stale revoke changed the replacement mark", err)
			}
			input := pageToolInput{ID: page.ID, Action: "patch", Items: json.RawMessage(`[{"type":"metric","key":"streak","label":"Count","value":"17"}]`)}
			args := PageJSON(map[string]any{"action": input.Action, "id": input.ID, "items": input.Items})
			_, err = service.usePageSlots(ctx, "next", db.AssistantPageWriter{Kind: db.AssistantPageByRoutine}, input, args)
			if err != nil {
				t.Fatal(err)
			}
			waitRefresh(t, ctx, runner.stopped)
			requireRefreshRetired(t, service, database, page.ID)
		})
	}
}

func pendingItemsWrite(t *testing.T, ctx context.Context, service *Component, database *db.DB, id string) func() {
	t.Helper()
	store := slotSnapshotStore{database, newRefreshBarrier()}
	done := make(chan error, 1)
	go func() {
		_, err := service.pagePatchByWriter(ctx, store, PageCaller{main: true, machine: "server", session: "main-1"},
			pageToolInput{ID: id, Items: json.RawMessage(`[{"type":"metric","key":"streak","label":"Count","value":"17"}]`)})
		done <- err
	}()
	waitRefresh(t, ctx, store.barrier.committed)
	return func() {
		t.Helper()
		close(store.barrier.resume)
		if err := waitRefresh(t, ctx, done); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPageSlotWriterPendingAfterSnapshot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, _, database, page := refreshFixture(t)
	finishWrite := pendingItemsWrite(t, ctx, service, database, page.ID)
	marked, err := database.MarkAssistantPageRefresh(ctx, page.ID, "phone", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	run, _, _ := service.beginPageRefresh(page, time.Now(), nil)
	if !service.finishPageRefresh(ctx, page.ID, run, refreshStateFailed, refreshOutcomeFailed, time.Now()) {
		t.Fatal("missing terminal state")
	}
	finishWrite()
	updated, err := database.AssistantPage(ctx, page.ID)
	if err != nil || updated.Version != page.Version+1 || updated.RefreshID != marked.RefreshID || updated.RefreshAskedAt == nil {
		t.Fatal("pending mark lost", err)
	}
	if status, _, _, _ := service.PageRefreshOf(page.ID); status != refreshStateFailed {
		t.Fatal("writer ignored the pending mark on the updated row")
	}
}

func TestPageSlotWriterAfterPendingCleared(t *testing.T) {
	for _, state := range []string{refreshStateFailed, refreshStateNoReading} {
		t.Run(state, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			service, runner, database, page := refreshFixture(t)
			mustPage(t, service, page.ID, wire.UIRequest{Action: "persona.refresh"})
			waitRefresh(t, ctx, runner.ready)
			current, err := database.AssistantPage(ctx, page.ID)
			if err != nil {
				t.Fatal(err)
			}
			run := service.pages.events.refresh.runForWrite(current)
			if run == 0 {
				t.Fatal("missing pending run")
			}
			finishWrite := pendingItemsWrite(t, ctx, service, database, page.ID)
			service.settlePageRefresh(page.ID, page.RoutineID, run, state == refreshStateFailed)
			waitRefresh(t, ctx, runner.stopped)
			if status, _, _, _ := service.PageRefreshOf(page.ID); status != state {
				t.Fatalf("expected %s, got %s", state, status)
			}
			finishWrite()
			updated, err := database.AssistantPage(ctx, page.ID)
			if err != nil || updated.Version != current.Version+1 || updated.RefreshAskedAt != nil {
				t.Fatal("items write did not commit without a pending mark", err)
			}
			requireRefreshRetired(t, service, database, page.ID)
		})
	}
}
