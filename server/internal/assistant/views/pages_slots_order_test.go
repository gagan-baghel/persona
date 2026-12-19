package views

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func writeStreak(ctx context.Context, service *Component, store PageStore, id string) error {
	_, err := service.pagePatchByWriter(ctx, store, PageCaller{main: true, machine: "server", session: "main-1"},
		pageToolInput{ID: id, Items: json.RawMessage(`[{"type":"metric","key":"streak","label":"Count","value":"17"}]`)})
	return err
}

func writerBehindClear(t *testing.T, ctx context.Context, service *Component, database *db.DB, mark *db.AssistantPageRow) func() {
	t.Helper()
	conn, err := pgx.Connect(ctx, os.Getenv("PERSONA_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(context.Background()) })
	tag, err := tx.Exec(ctx, `UPDATE assistant_pages SET refresh_asked_at=NULL, refresh_device='', refresh_id=NULL
		WHERE id=$1 AND refresh_id=$2::text::uuid`, mark.ID, mark.RefreshID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("missing mark", err)
	}
	done := make(chan error, 1)
	go func() { done <- writeStreak(ctx, service, database, mark.ID) }()
	for {
		var blocked bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE NOT granted
			AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatal("writer did not wait for the mark", err)
		case <-time.After(time.Millisecond):
		}
	}
	return func() {
		t.Helper()
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := waitRefresh(t, ctx, done); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPageSlotWriterBehindTerminal(t *testing.T) {
	for _, state := range []string{refreshStateFailed, refreshStateNoReading} {
		for _, order := range []string{"finish first", "write first"} {
			t.Run(state+"/"+order, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				service, _, database, page := refreshFixture(t)
				request := pageRequest{s: service, st: database, device: "phone", now: time.Now()}
				run, _, _ := service.beginPageRefresh(page, request.now, nil)
				mark, err := request.markPageRefresh(ctx, page, run)
				if err != nil {
					t.Fatal(err)
				}
				write := writerBehindClear(t, ctx, service, database, mark)
				finish := func() {
					service.finishPageRefresh(ctx, page.ID, run, state, refreshOutcomeFailed, time.Now())
				}
				if order == "finish first" {
					finish()
					write()
				} else {
					write()
					finish()
				}
				requireRefreshRetired(t, service, database, page.ID)
			})
		}
	}
}

type rollbackItemsStore struct{ PageStore }

func (store rollbackItemsStore) WithAssistantPageReading(ctx context.Context, write func(context.Context) (*db.AssistantPageRow, error)) error {
	return store.PageStore.WithAssistantPageReading(ctx, func(locked context.Context) (*db.AssistantPageRow, error) {
		if _, err := write(locked); err != nil {
			return nil, err
		}
		return nil, context.Canceled
	})
}

func TestPageSlotWriterRetiresOnlyCommittedRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, _, database, page := refreshFixture(t)
	run, _, _ := service.beginPageRefresh(page, time.Now(), nil)
	if err := writeStreak(ctx, service, database, page.ID); err != nil {
		t.Fatal(err)
	}
	if !service.finishPageRefresh(ctx, page.ID, run, refreshStateFailed, refreshOutcomeFailed, time.Now()) {
		t.Fatal("write retired an unmarked request")
	}
	if err := writeStreak(ctx, service, rollbackItemsStore{database}, page.ID); !errors.Is(err, context.Canceled) {
		t.Fatal("expected rollback", err)
	}
	if state, _, _, _ := service.PageRefreshOf(page.ID); state != refreshStateFailed {
		t.Fatal("unmarked request or rolled back write lost its terminal state")
	}
	store := readingCommitStore{database, newRefreshBarrier()}
	done := make(chan error, 1)
	go func() { done <- writeStreak(ctx, service, store, page.ID) }()
	waitRefresh(t, ctx, store.barrier.committed)
	replacement, _, _ := service.beginPageRefresh(page, time.Now(), nil)
	if replacement == 0 || !service.finishPageRefresh(ctx, page.ID, replacement, refreshStateNoReading, refreshOutcomeNoReading, time.Now()) {
		t.Fatal("could not start replacement")
	}
	close(store.barrier.resume)
	if err := waitRefresh(t, ctx, done); err != nil {
		t.Fatal(err)
	}
	if state, _, _, _ := service.PageRefreshOf(page.ID); state != refreshStateNoReading {
		t.Fatal("old commit callback retired the replacement")
	}
}

func TestPageSlotOldRequestDuringReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	service, runner, database, old := refreshFixture(t)
	mustPage(t, service, old.ID, wire.UIRequest{Action: "persona.refresh"})
	waitRefresh(t, ctx, runner.ready)
	if _, err := database.UnbindAssistantPageByRoutine(ctx, old.RoutineID, time.Now()); err != nil {
		t.Fatal(err)
	}
	next, _, err := database.BindAssistantPageRoutineWithGrant(ctx, old.ID, "next", time.Now(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	grantStreak(t, service, old.ID)
	store := refreshCommitStore{DB: database, mark: newRefreshBarrier()}
	blocked := blockedRefreshStore{database, make(chan struct{}), make(chan struct{})}
	start := func(ctx context.Context, store PageStore, page *db.AssistantPageRow) <-chan error {
		done := make(chan error, 1)
		go func() {
			request := pageRequest{s: service, st: store, device: "phone", l: i18n.En, version: 10, loc: time.UTC, now: time.Now()}
			result, err := request.pageRefresh(ctx, page)
			if err == nil && result.Toast != "Checking now…" {
				err = errors.New(result.Toast)
			}
			done <- err
		}()
		return done
	}
	replacement := start(context.WithValue(ctx, refreshBarrier{}, store.mark), store, next)
	waitRefresh(t, ctx, store.mark.committed)
	waitRefresh(t, ctx, runner.stopped)
	stale := start(ctx, blocked, old)
	waitRefresh(t, ctx, blocked.entered)
	close(store.mark.resume)
	if err := waitRefresh(t, ctx, replacement); err != nil {
		t.Errorf("replacement lost its turn: %v", err)
	} else {
		waitRefresh(t, ctx, runner.ready)
	}
	close(blocked.release)
	if err := waitRefresh(t, ctx, stale); !errors.Is(err, db.ErrPageSlotDenied) {
		t.Fatal("stale request bypassed binding", err)
	}
	service.PageRoutineUnbound(old.ID, old.RoutineID, old.RoutineEpoch)
	assertSlotWatcher(t, ctx, service, database, old.ID, "phone")
}
