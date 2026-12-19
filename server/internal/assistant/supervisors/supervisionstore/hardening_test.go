package supervisionstore_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	a "github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestMemorySupervisorPrimitives(t *testing.T) {
	ctx := context.Background()
	loads := 0
	d := a.Open(nil, "main", "background", nil).Shared(new(a.Cache), []string{"direction", "main", "background"}, func(ctx context.Context, add func(string, string, string)) {
		loads++
		add("alpha", "lead", "Alpha")
	}, nil)
	for range 3 {
		v, ok := d.ActiveSupervisor(ctx, "direction")
		lead, found := d.SpaceSupervisorOf(ctx, "alpha")
		all, err := d.ActiveSupervisors(ctx)
		target := a.NewTarget("alpha", "other", "other")
		if err != nil || len(all) != 2 || !ok || !v.IsDirection() || !found || !lead.IsSpace() || lead.ID != "lead" ||
			d.SupervisionRoleOf(ctx, "lead") != supervisionrole.RoleLeader() ||
			!slices.Equal(d.SupervisionChainAbove(ctx, "other", "alpha"), []string{"other", "lead", "main"}) ||
			!d.CanGovern(ctx, "lead", target) || d.CanGovern(ctx, "lead", target.WithPrivacyBlocked()) {
			t.Fatal(all, err)
		}
	}
	t.Run("USM09NoSpaceSeat", func(t *testing.T) {
		if got := d.SupervisionChainAbove(ctx, "other", "unmanaged"); !slices.Equal(got, []string{"other", "main"}) {
			t.Fatal(got)
		}
	})
	if loads != 1 {
		t.Fatal(loads)
	}
}

func TestTrackSupervisorObject(t *testing.T) {
	raw, err := json.Marshal(assistantwire.Track{Supervisor: assistantwire.ActiveTrackSupervisor("lead", "Alpha")})
	var track struct{ Supervisor map[string]string }
	if err != nil || json.Unmarshal(raw, &track) != nil || track.Supervisor["conversation_id"] != "lead" || track.Supervisor["name"] != "Alpha" || track.Supervisor["state"] != "active" || assistantwire.ActiveTrackSupervisor("", "") != nil {
		t.Fatal(string(raw), err)
	}
}

func TestLeadersEncodingFailure(t *testing.T) {
	for _, scope := range []string{"all", "direction"} {
		w := httptest.NewRecorder()
		a.Leaders(a.Open(nil, "", "", nil), w, httptest.NewRequest("GET", "/leaders?scope="+scope, nil), func(context.Context) ([]any, error) { return []any{make(chan int)}, nil })
		if w.Code != 503 {
			t.Fatal(w.Code)
		}
	}
}

type flakyStore struct {
	*db.DB
	reads int
	fail  bool
}

func (st *flakyStore) Transaction(ctx context.Context, fn func(pgx.Tx) error) error {
	st.reads++
	if st.fail {
		return errors.New("offline")
	}
	return st.DB.Transaction(ctx, fn)
}

func checkLastGood(t *testing.T, st *db.DB) {
	ctx := context.Background()
	repo := &flakyStore{DB: st}
	cache := new(a.Cache)
	d := a.Open(repo, "main-1", "background-1", nil).Shared(cache, nil, nil, nil)
	for range 4 {
		if d.SupervisionRoleOf(ctx, "lead-dir-1") != supervisionrole.RoleLeader() {
			t.Fatal("role")
		}
		d.SpaceSupervisorOf(ctx, "space-alpha")
		d.SupervisionChainAbove(ctx, "side-1", "space-alpha")
	}
	if repo.reads != 1 {
		t.Fatal(repo.reads)
	}
	repo.fail = true
	cache.Invalidate()
	if d.SupervisionRoleOf(ctx, "lead-dir-1") != supervisionrole.RoleLeader() || repo.reads != 2 {
		t.Fatal("lost cached authority")
	}
	cache.ProfileChanged("main-1", "lead-space-1", []string{"next"})
	if _, ok := d.SpaceSupervisorOf(ctx, "space-alpha"); ok {
		t.Fatal("background retained space seat")
	}
	if d.SupervisionRoleOf(ctx, "lead-dir-1").IsLeader() || !d.SupervisionRoleOf(ctx, "next").IsLeader() {
		t.Fatal("stale profile after commit")
	}
	cache.Forget("next")
	if d.SupervisionRoleOf(ctx, "next").IsLeader() {
		t.Fatal("revoked seat restored during outage")
	}
}

// A cancelled caller must not cancel the shared read, and a blocked read
// must not hold the publication mutex or overwrite a later invalidation.
func TestSharedRefreshCancellationAndInvalidation(t *testing.T) {
	c := new(a.Cache)
	started, release := make(chan struct{}), make(chan struct{})
	loads := 0
	d := a.Open(nil, "main", "background", nil).Shared(c, nil, func(ctx context.Context, add func(string, string, string)) {
		loads++
		if loads == 1 {
			if ctx.Err() != nil {
				t.Error("shared refresh inherited request cancellation")
			}
			close(started)
			<-release
			add("alpha", "old", "Alpha")
		} else {
			add("alpha", "new", "Alpha")
		}
	}, nil)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan struct{})
	go func() { defer close(done); d.ActiveSupervisors(cancelled) }()
	<-started
	invalidated := make(chan struct{})
	go func() { c.Invalidate(); c.ProfileChanged("main", "background", nil); close(invalidated) }()
	select {
	case <-invalidated:
	case <-time.After(time.Second):
		t.Error("cache mutation blocked on refresh")
	}
	close(release)
	<-done
	if got, ok := d.SpaceSupervisorOf(t.Context(), "alpha"); !ok || got.ID != "new" || loads != 2 {
		t.Fatal(got, loads)
	}
}
