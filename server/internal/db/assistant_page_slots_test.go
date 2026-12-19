package db

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestAssistantPageSlotBindCommitBarrier(t *testing.T) {
	for _, change := range []string{"revoke", "narrow"} {
		t.Run(change, func(t *testing.T) {
			database, ctx := pagesDB(t)
			page := mustKeep(t, database, mustCreate(t, database, draft(1, "session", "Tracker", pagesBase)), pagesBase)
			bind := func() (bool, error) {
				_, changed, err := database.BindAssistantPageRoutineWithGrant(ctx, page.ID, "routine", pagesBase, "owner")
				return changed, err
			}
			committed := make(chan error, 1)
			resume := make(chan struct{})
			retried := make(chan error, 1)
			go func() {
				changed, err := bind()
				if !changed && err == nil {
					err = errors.New("first bind did not change page")
				}
				committed <- err
				select {
				case <-resume:
				case <-t.Context().Done():
					return
				}
				changed, err = bind()
				if changed && err == nil {
					err = errors.New("repeat bind changed page")
				}
				retried <- err
			}()
			if err := <-committed; err != nil {
				t.Fatal(err)
			}
			grants, err := database.AssistantPageGrants(ctx, page.ID)
			if err != nil || len(grants) != 1 || grants[0].GranteeRef != "routine" {
				t.Fatal("binding visible without initial grant", err)
			}
			if change == "revoke" {
				if removed, err := database.RevokeAssistantPageData(ctx, page.ID, AssistantPageGrantRoutine, "routine"); !removed || err != nil {
					t.Fatal("revoke", err)
				}
			} else {
				grant := grants[0]
				grant.Slots = json.RawMessage(`{"items":{"streak":"metric"}}`)
				if _, err := database.GrantAssistantPageSlots(ctx, grant, page.Version); err != nil {
					t.Fatal(err)
				}
			}
			before, err := database.AssistantPageGrants(ctx, page.ID)
			if err != nil {
				t.Fatal(err)
			}
			close(resume)
			if err := <-retried; err != nil {
				t.Fatal(err)
			}
			after, err := database.AssistantPageGrants(ctx, page.ID)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("repeat bind overwrote an owner change", err)
			}
		})
	}
}

func TestAssistantPageSlotInitialGrantRollback(t *testing.T) {
	database, ctx := pagesDB(t)
	page := mustCreate(t, database, draft(1, "session", "Tracker", pagesBase))
	if _, _, err := database.BindAssistantPageRoutine(ctx, page.ID, "first", pagesBase); err != nil {
		t.Fatal(err)
	}
	kept := mustKeep(t, database, mustCreate(t, database, draft(2, "session", "Total", pagesBase)), pagesBase)
	if _, err := database.pool.Exec(ctx, `ALTER TABLE assistant_page_grants ADD CONSTRAINT reject_initial CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := database.pool.Exec(ctx, `ALTER TABLE assistant_page_grants DROP CONSTRAINT reject_initial`); err != nil {
			t.Error(err)
		}
	}()
	keep := AssistantPageKeep{OfferView: page.OfferView, At: pagesBase, RoutineSlots: func(*AssistantPageRow) json.RawMessage {
		return json.RawMessage(`{"reading":true}`)
	}}
	if _, _, err := database.KeepAssistantPage(ctx, keep); err == nil {
		t.Fatal("keep did not attempt a grant")
	}
	if _, _, err := database.BindAssistantPageRoutineWithGrant(ctx, kept.ID, "second", pagesBase, "owner"); err == nil {
		t.Fatal("bind did not attempt a grant")
	}
	if current, err := database.AssistantPage(ctx, page.ID); err != nil || current.Status != AssistantPageDraft {
		t.Fatal("keep committed without grant", err)
	}
	if current, err := database.AssistantPage(ctx, kept.ID); err != nil || current.RoutineID != "" {
		t.Fatal("bind committed without grant", err)
	}
}

func TestAssistantPageSlotPauseMark(t *testing.T) {
	database, ctx := pagesDB(t)
	page := mustKeep(t, database, mustCreate(t, database, draft(1, "session", "Tracker", pagesBase)), pagesBase)
	marked, err := database.MarkAssistantPageRefresh(ctx, page.ID, "phone", pagesBase)
	if err != nil {
		t.Fatal(err)
	}
	paused, changed, err := database.PauseAssistantPage(ctx, page.ID, true, pagesBase)
	if err != nil || !changed || paused.RefreshAskedAt != nil || paused.RefreshID != "" || paused.RefreshDevice != "" ||
		!reflect.DeepEqual(paused.ClearedRefresh, marked.RefreshMark()) {
		t.Fatal("pause did not consume exactly the prior mark", err)
	}
}

func TestAssistantPageSlotDiscardOnlyItsMark(t *testing.T) {
	database, ctx := pagesDB(t)
	page := mustKeep(t, database, mustCreate(t, database, draft(1, "session", "Tracker", pagesBase)), pagesBase)
	mark := func() *AssistantPageRow {
		t.Helper()
		row, err := database.MarkAssistantPageRefresh(ctx, page.ID, "phone", pagesBase)
		if err != nil || row.RefreshID == "" {
			t.Fatalf("mark: %v", err)
		}
		return row
	}
	first, next := mark(), mark()
	if first.RefreshID == next.RefreshID {
		t.Fatal("reused refresh identity")
	}
	if err := database.DiscardAssistantPageRefresh(ctx, first); err != nil {
		t.Fatal(err)
	}
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshID != next.RefreshID || current.RefreshAskedAt == nil || current.RefreshDevice != "phone" {
		t.Fatalf("stale cleanup removed the replacement: %v", err)
	}
	if err := database.DiscardAssistantPageRefresh(ctx, next); err != nil {
		t.Fatal(err)
	}
	current, err = database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshID != "" || current.RefreshAskedAt != nil || current.RefreshDevice != "" || !current.UpdatedAt.Equal(next.UpdatedAt) {
		t.Fatalf("discard failed or changed content metadata: %v", err)
	}
}

func TestAssistantPageSlotDiscardLegacyMark(t *testing.T) {
	database, ctx := pagesDB(t)
	page := mustKeep(t, database, mustCreate(t, database, draft(1, "session", "Tracker", pagesBase)), pagesBase)
	_, err := database.pool.Exec(ctx, `UPDATE assistant_pages SET refresh_asked_at=$2, refresh_device='phone', refresh_id=NULL WHERE id=$1`, page.ID, pagesBase)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := database.AssistantPage(ctx, page.ID)
	if err != nil || legacy.RefreshID != "" || legacy.RefreshAskedAt == nil {
		t.Fatal("missing legacy mark", err)
	}
	other := legacy.RefreshAskedAt.Add(time.Microsecond)
	for _, stale := range []AssistantPageRow{
		{ID: page.ID, RefreshAskedAt: legacy.RefreshAskedAt, RefreshDevice: "tablet"},
		{ID: page.ID, RefreshAskedAt: &other, RefreshDevice: "phone"},
	} {
		if err := database.DiscardAssistantPageRefresh(ctx, &stale); err != nil {
			t.Fatal(err)
		}
	}
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshAskedAt == nil {
		t.Fatal("mismatched cleanup erased legacy mark", err)
	}
	if err := database.DiscardAssistantPageRefresh(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	current, err = database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshAskedAt != nil || current.RefreshDevice != "" {
		t.Fatal("legacy cleanup failed", err)
	}
	next, err := database.MarkAssistantPageRefresh(ctx, page.ID, "phone", *legacy.RefreshAskedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.DiscardAssistantPageRefresh(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	current, err = database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshID != next.RefreshID || current.RefreshAskedAt == nil {
		t.Fatal("legacy cleanup erased replacement", err)
	}
}

func TestAssistantPageSlotFence(t *testing.T) {
	database, ctx := pagesDB(t)
	page := mustCreate(t, database, draft(1, "session", "Tracker", pagesBase))
	grant := AssistantPageGrantRow{PageID: page.ID, GranteeKind: AssistantPageGrantRoutine, GranteeRef: "routine", CreatedAt: pagesBase, Slots: json.RawMessage(`{"reading":true}`)}
	if _, err := database.GrantAssistantPageSlots(ctx, grant, page.Version); !errors.Is(err, ErrAssistantPageNotKept) {
		t.Fatal(err)
	}
	page = mustKeep(t, database, page, pagesBase)
	if _, _, err := database.BindAssistantPageRoutine(ctx, page.ID, "routine", pagesBase); err != nil {
		t.Fatal(err)
	}
	authorize := func() {
		t.Helper()
		if _, err := database.GrantAssistantPageSlots(ctx, grant, page.Version); err != nil {
			t.Fatal(err)
		}
	}
	authorize()
	checkDenied := func(routine string) {
		t.Helper()
		err := database.WithAssistantPageSlots(ctx, page.ID, routine, func(context.Context, *AssistantPageRow, json.RawMessage) error {
			t.Fatal("entered write path without permission")
			return nil
		})
		if !errors.Is(err, ErrPageSlotDenied) {
			t.Fatal(err)
		}
	}
	checkDenied("different")
	failure := errors.New("cancel refresh")
	err := database.WithAssistantPageSlots(ctx, page.ID, "routine", func(locked context.Context, current *AssistantPageRow, slots json.RawMessage) error {
		if len(slots) == 0 {
			t.Fatal("missing scope")
		}
		_, _, err := database.AddAssistantPageReading(locked, NewAssistantPageReading{PageID: current.ID, Reading: numReading(2), ByKind: AssistantPageByRoutine, At: pagesBase.Add(time.Minute)})
		if err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	after, err := database.AssistantPage(ctx, page.ID)
	if err != nil || after.WritesWindowN != page.WritesWindowN || after.Version != page.Version {
		t.Fatal("partial refresh", err)
	}
	if readings, err := database.AssistantPageReadings(ctx, page.ID, 1); err != nil || len(readings) != 0 {
		t.Fatal(readings, err)
	}
	tx, err := database.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM assistant_page_grants WHERE page_id=$1`, page.ID); err != nil {
		t.Fatal(err)
	}
	waiting := make(chan error, 1)
	go func() {
		waiting <- database.WithAssistantPageSlots(ctx, page.ID, "routine", func(context.Context, *AssistantPageRow, json.RawMessage) error { return failure })
	}()
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-waiting; !errors.Is(err, ErrPageSlotDenied) {
		t.Fatal(err)
	}
	if _, err := database.MarkAssistantPageRefresh(ctx, page.ID, "phone", pagesBase.Add(time.Minute)); !errors.Is(err, ErrPageSlotDenied) {
		t.Fatalf("marked without a routine grant: %v", err)
	}
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshAskedAt != nil || current.RefreshDevice != "" || !current.UpdatedAt.Equal(after.UpdatedAt) {
		t.Fatalf("denied mark changed the page: %v", err)
	}
	authorize()
	if _, _, err := database.PauseAssistantPage(ctx, page.ID, true, pagesBase); err != nil {
		t.Fatal(err)
	}
	checkDenied("routine")
	if _, _, err := database.RemoveAssistantPage(ctx, page.ID, AssistantPageRemovedByOwner, pagesBase); err != nil {
		t.Fatal(err)
	}
	checkDenied("routine")
	if _, err := database.DeleteAssistantPage(ctx, page.ID); err != nil {
		t.Fatal(err)
	}
	checkDenied("routine")
}
