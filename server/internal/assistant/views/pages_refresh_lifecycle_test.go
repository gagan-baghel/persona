package views

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func refreshFixture(t *testing.T) (*Component, refreshSlotHost, *db.DB, *db.AssistantPageRow) {
	t.Helper()
	_, host, database := pagesTestService(t)
	page := keptWatchPage(t, database, "Totals", "heart", `{"display":"number","question":"Count"}`, runPageView, false, false, time.Now())
	page, _, err := database.BindAssistantPageRoutine(t.Context(), page.ID, "routine", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	runner := refreshSlotHost{slotHost{host, page.ID}, make(chan struct{}, 4), make(chan struct{}, 4)}
	service := New(runner)
	t.Cleanup(func() { service.cancelPageRefresh(page.ID) })
	grantStreak(t, service, page.ID)
	return service, runner, database, page
}

func requireRefreshRetired(t *testing.T, service *Component, database *db.DB, id string) {
	t.Helper()
	current, err := database.AssistantPage(t.Context(), id)
	if err != nil || current.RefreshAskedAt != nil || current.RefreshDevice != "" || current.RefreshID != "" {
		t.Errorf("persisted refresh survived: %v", err)
	}
	if state, _, _, ok := service.PageRefreshOf(id); ok {
		t.Errorf("active refresh survived: %s", state)
	}
	if result := mustPage(t, service, id, wire.UIRequest{Action: "persona.refresh"}); result.Toast != "Checking now…" {
		t.Fatalf("immediate retry: %s", result.Toast)
	}
}

func TestPageSlotLateReading(t *testing.T) {
	for _, delay := range []time.Duration{0, time.Microsecond} {
		t.Run(delay.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			service, runner, database, page := refreshFixture(t)
			before, _, err := database.AddAssistantPageReading(ctx, db.NewAssistantPageReading{
				PageID: page.ID, Reading: json.RawMessage(`{"value":1}`), ByKind: db.AssistantPageByAgent, At: time.Now(),
			})
			if err != nil {
				t.Fatal(err)
			}
			request := pageRequest{s: service, st: database, device: "phone", l: i18n.En, version: 10, loc: time.UTC, now: before.ContentAt.Add(delay)}
			if result, err := request.pageRefresh(ctx, page); err != nil || result.Toast != "Checking now…" {
				t.Fatalf("refresh: %v %s", err, result.Toast)
			}
			waitRefresh(t, ctx, runner.ready)
			first, err := database.AssistantPage(ctx, page.ID)
			if err != nil || first.RefreshID == "" {
				t.Fatal("missing first mark", err)
			}
			service.PageReadingWritten(ctx, before)
			current, err := database.AssistantPage(ctx, page.ID)
			if err != nil || current.RefreshID != first.RefreshID || current.RefreshAskedAt == nil || !current.RefreshAskedAt.Equal(*first.RefreshAskedAt) {
				t.Fatal("old reading erased a newer mark", err)
			}
			assertSlotWatcher(t, ctx, service, database, page.ID, "phone")
			if err := patchStreak(ctx, service, page.ID, "42"); err != nil {
				t.Fatal(err)
			}
			waitRefresh(t, ctx, runner.stopped)
			requireRefreshRetired(t, service, database, page.ID)
			waitRefresh(t, ctx, runner.ready)
			written, _, err := database.AddAssistantPageReading(ctx, db.NewAssistantPageReading{
				PageID: page.ID, Reading: json.RawMessage(`{"value":2}`), ByKind: db.AssistantPageByAgent, At: time.Now(),
			})
			if err != nil {
				t.Fatal(err)
			}
			current, err = database.AssistantPage(ctx, page.ID)
			if err != nil || current.RefreshAskedAt != nil || current.RefreshID != "" || current.RefreshDevice != "" {
				t.Fatal("reading committed without retiring the pending mark", err)
			}
			service.PageReadingWritten(ctx, written)
			waitRefresh(t, ctx, runner.stopped)
			requireRefreshRetired(t, service, database, page.ID)
			waitRefresh(t, ctx, runner.ready)
			service.PageReadingWritten(ctx, written)
			assertSlotWatcher(t, ctx, service, database, page.ID, "phone")
		})
	}
}

func TestPageSlotWatchTimeout(t *testing.T) {
	service, _, database, page := refreshFixture(t)
	ctx := t.Context()
	request := pageRequest{s: service, st: database, device: "phone", now: time.Now()}
	watch, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	runID, _, _ := service.beginPageRefresh(page, request.now, cancel)
	if _, err := request.markPageRefresh(ctx, page, runID); err != nil {
		t.Fatal(err)
	}
	service.runPageRefresh(watch, page.ID, page.RoutineID, runID, request.now)
	if watch.Err() != context.DeadlineExceeded {
		t.Fatalf("watch ended with %v", watch.Err())
	}
	requireRefreshRetired(t, service, database, page.ID)
}

func TestPageSlotExpiredMarkOnOpen(t *testing.T) {
	service, _, database, page := refreshFixture(t)
	if _, err := database.MarkAssistantPageRefresh(t.Context(), page.ID, "phone", time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	mustPage(t, service, page.ID, wire.UIRequest{})
	requireRefreshRetired(t, service, database, page.ID)
}

type readingCommitStore struct {
	PageStore
	barrier refreshBarrier
}

func (store readingCommitStore) WithAssistantPageReading(ctx context.Context, write func(context.Context) (*db.AssistantPageRow, error)) error {
	err := store.PageStore.WithAssistantPageReading(ctx, write)
	store.barrier.pause(ctx)
	return err
}

func TestPageSlotWriterCommitBarrier(t *testing.T) {
	for _, mode := range []string{"reading", "combined", "combined with pending"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			service, runner, database, page := refreshFixture(t)
			start := func() {
				t.Helper()
				if result := mustPage(t, service, page.ID, wire.UIRequest{Action: "persona.refresh"}); result.Toast != "Checking now…" {
					t.Fatal(result.Toast)
				}
				waitRefresh(t, ctx, runner.ready)
			}
			input := pageToolInput{ID: page.ID, Reading: json.RawMessage(`{"value":1}`)}
			if mode != "reading" {
				input.Items = json.RawMessage(`[{"type":"metric","key":"streak","label":"Count","value":"41"}]`)
			}
			if mode == "combined with pending" {
				start()
			}
			store := readingCommitStore{database, newRefreshBarrier()}
			done := make(chan error, 1)
			go func() {
				caller := PageCaller{machine: "server", session: "main-1", main: true}
				_, err := service.pagePatchByWriter(ctx, store, caller, input)
				done <- err
			}()
			waitRefresh(t, ctx, store.barrier.committed)
			current, err := database.AssistantPage(ctx, page.ID)
			if err != nil || current.RefreshAskedAt != nil || current.RefreshID != "" || current.RefreshDevice != "" {
				t.Fatal("writer committed a pending mark", err)
			}
			readings, err := database.AssistantPageReadings(ctx, page.ID, 1)
			if err != nil || len(readings) != 1 {
				t.Fatal("no committed reading", err)
			}
			if mode == "combined with pending" {
				mustPage(t, service, page.ID, wire.UIRequest{Action: revokeAction(t, service, page.ID)})
				waitRefresh(t, ctx, runner.stopped)
				grantStreak(t, service, page.ID)
			}
			start()
			close(store.barrier.resume)
			if err := waitRefresh(t, ctx, done); err != nil {
				t.Fatal(err)
			}
			assertSlotWatcher(t, ctx, service, database, page.ID, "phone")
			if err := patchStreak(ctx, service, page.ID, "42"); err != nil {
				t.Fatal(err)
			}
			waitRefresh(t, ctx, runner.stopped)
			requireRefreshRetired(t, service, database, page.ID)
		})
	}
}

func TestPageSlotTimeoutKeepsReplacement(t *testing.T) {
	service, _, database, page := refreshFixture(t)
	ctx := t.Context()
	request := pageRequest{s: service, st: database, device: "phone", now: time.Now()}
	watch, cancel := context.WithCancel(ctx)
	defer cancel()
	runID, _, _ := service.beginPageRefresh(page, request.now, cancel)
	if _, err := request.markPageRefresh(ctx, page, runID); err != nil {
		t.Fatal(err)
	}
	newer, err := database.MarkAssistantPageRefresh(ctx, page.ID, request.device, request.now)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	service.runPageRefresh(watch, page.ID, page.RoutineID, runID, request.now)
	current, err := database.AssistantPage(ctx, page.ID)
	if err != nil || current.RefreshID != newer.RefreshID || current.RefreshAskedAt == nil {
		t.Fatal("cleanup erased a replacement mark", err)
	}
	if _, _, _, ok := service.PageRefreshOf(page.ID); ok {
		t.Fatal("canceled watcher still active")
	}
}
