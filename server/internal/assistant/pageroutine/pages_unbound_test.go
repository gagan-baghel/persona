package pageroutine

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type pendingUnbindStore struct {
	*db.DB
	committed chan struct{}
	resume    chan struct{}
}

func (store pendingUnbindStore) UnbindAssistantPageByRoutine(ctx context.Context, routine string, at time.Time) (*db.AssistantPageRow, error) {
	row, err := store.DB.UnbindAssistantPageByRoutine(ctx, routine, at)
	if routine == "first" && err == nil {
		select {
		case <-store.resume:
			return row, err
		default:
		}
		close(store.committed)
		select {
		case <-store.resume:
		case <-ctx.Done():
		}
	}
	return row, err
}

type unbindViewsHost struct {
	promptViewsHost
	started chan string
	stopped chan string
}

func (host unbindViewsHost) Lang(context.Context) i18n.Lang          { return i18n.En }
func (host unbindViewsHost) Location(context.Context) *time.Location { return time.UTC }
func (host unbindViewsHost) WebBase(context.Context) string          { return "" }
func (host unbindViewsHost) DashboardsSetting(context.Context) bool  { return true }
func (host unbindViewsHost) Event(context.Context, map[string]any)   {}
func (host unbindViewsHost) PageRoutineTimes(context.Context, string) (time.Time, time.Time, time.Time, bool) {
	return time.Time{}, time.Time{}, time.Time{}, false
}
func (host unbindViewsHost) RunTaskNow(ctx context.Context, id string, at time.Time) (proto.Session, error) {
	host.started <- id
	<-ctx.Done()
	host.stopped <- id
	return proto.Session{}, ctx.Err()
}
func (host unbindViewsHost) BusyTaskRun(context.Context, string, error) (proto.Session, bool) {
	return proto.Session{}, false
}

func TestPageRoutineUnboundWhileChecking(t *testing.T) {
	checkPageRoutineUnbound(t, "second")
}

func TestPageRoutineSameBindingUnbound(t *testing.T) {
	checkPageRoutineUnbound(t, "first")
}

func checkPageRoutineUnbound(t *testing.T, replacement string) {
	t.Helper()
	for _, order := range []string{"unbind first", "replacement first"} {
		t.Run(order, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			url := os.Getenv(dbtest.Env)
			if url == "" {
				t.Skip(dbtest.Env + " is unset")
			}
			database, err := db.Open(ctx, url, db.ManagerSet)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(database.Close)
			if err := database.TruncateForTest(ctx); err != nil {
				t.Fatal(err)
			}
			store := pendingUnbindStore{database, make(chan struct{}), make(chan struct{})}
			host := unbindViewsHost{promptViewsHost{store: store}, make(chan string, 2), make(chan string, 2)}
			component := views.New(host)
			_, fake := newFake(t)
			service := New(promptHost{fake, component})
			id := db.NewAssistantPageID()
			if _, err := database.CreateAssistantPage(ctx, db.NewAssistantPage{
				ID: id, Title: "Summary", OwnerKind: db.AssistantPageOwnerMain, CreatedMachine: "server",
				CreatedSession: "main-1", OfferView: "view-" + id, At: time.Now(),
				Watch: []byte(`{"display":"number","question":"Count"}`),
				View:  []byte(`{"fallback":"Summary","sections":[{"items":[{"type":"text","key":"summary","text":"Count"}]}]}`),
			}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := database.KeepAssistantPage(ctx, db.AssistantPageKeep{OfferView: "view-" + id, At: time.Now()}); err != nil {
				t.Fatal(err)
			}
			wait := func(signal <-chan string, want string) {
				t.Helper()
				select {
				case got := <-signal:
					if got != want {
						t.Fatalf("got %s, want %s", got, want)
					}
				case <-ctx.Done():
					t.Fatal("missing watcher transition", want)
				}
			}
			start := func(routine string) {
				t.Helper()
				if _, _, err := database.BindAssistantPageRoutineWithGrant(ctx, id, routine, time.Now(), "owner"); err != nil {
					t.Fatal(err)
				}
				result, err := component.PageUI(ctx, i18n.En, id, wire.UIRequest{Action: "persona.refresh", Context: &wire.UIContext{UIVersion: 10}}, "phone")
				if err != nil || result.Toast != "Checking now…" {
					t.Fatalf("refresh %s: %s, %v", routine, result.Toast, err)
				}
				wait(host.started, routine)
			}
			start("first")
			done := make(chan struct{})
			go func() {
				service.Unbound(ctx, "first")
				close(done)
			}()
			select {
			case <-store.committed:
			case <-ctx.Done():
				t.Fatal("unbind did not commit")
			}
			if order == "replacement first" {
				start(replacement)
			}
			close(store.resume)
			<-done
			if order == "unbind first" {
				if _, _, _, ok := component.PageRefreshOf(id); ok {
					t.Fatal("unbound routine left a checking entry")
				}
				start(replacement)
			}
			wait(host.stopped, "first")
			current, err := database.AssistantPage(ctx, id)
			state, _, _, _ := component.PageRefreshOf(id)
			if err != nil || current.RoutineID != replacement || current.RefreshID == "" || state != views.RefreshStateChecking {
				t.Fatal("old unbind retired replacement", state, err)
			}
			service.Unbound(ctx, replacement)
			wait(host.stopped, replacement)
			if _, _, _, ok := component.PageRefreshOf(id); ok {
				t.Fatal("second watcher still present")
			}
		})
	}
}
