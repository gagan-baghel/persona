package grouptest

import (
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"net/http"
	"testing"
	"time"
)

// CacheSnapshot records both private caches without refreshing either of them.
type CacheSnapshot struct {
	Generation            uint64
	At                    time.Time
	Profile, Book, Digest string
	Loaded                bool
}
type CacheManager struct {
	http.Handler
	Observe       func() CacheSnapshot
	Prime         func() CacheSnapshot
	ExpireProfile func()
	SetAlias      func(string)
}
type CacheFactory func(*testing.T, platform.Store) CacheManager

func (before CacheSnapshot) AssertUnchanged(t *testing.T, after CacheSnapshot) {
	t.Helper()
	if before != after {
		t.Fatalf("cache changed without a commit: before=%+v after=%+v", before, after)
	}
}
func CheckConversationGroupsAtomicCache(t *testing.T, manager CacheFactory) {
	for _, mode := range []string{"success", "profile", "tags", "failure"} {
		t.Run(mode, func(t *testing.T) {
			st := new(Store)
			Seed(t, st, "server")
			s := manager(t, st)
			before := s.Prime()
			RaceMove(t, st, s, mode)
			if mode != "success" {
				before.AssertUnchanged(t, s.Observe())
				return
			}
			after, rows := s.Observe(), Pair(t, st)
			if after.Generation != before.Generation+1 || !after.Loaded || after.Profile != rows[0].JSON || after.Book != rows[1].JSON {
				t.Fatal("move must install the committed pair exactly once")
			}
		})
	}
}

func CheckConversationGroupsAtomicRefusalCaches(t *testing.T, manager CacheFactory) {
	for _, run := range RefusalSchedules() {
		t.Run(run.Name, func(t *testing.T) {
			st := new(Store)
			var store platform.Store = st
			if run.BatchOnly {
				store = new(platformtest.MemStore)
			}
			Seed(t, store, "server")
			s := manager(t, store)
			if run.Alias != "" {
				s.SetAlias(run.Alias)
			}
			if run.PrimeTags {
				s.Prime()
			} else if run.PrimeProfile {
				s.ExpireProfile()
			}
			refuse := run.Prepare(t, st, s, manager(t, store), "server")
			before, checkRows := s.Observe(), UnchangedRows(t, store)
			if !run.PrimeTags && (before.Loaded || (before.Profile != "null") != run.PrimeProfile || !before.At.IsZero()) {
				t.Fatal("expected cold tags and a cold or expired profile")
			}
			refuse()
			before.AssertUnchanged(t, s.Observe())
			checkRows()
		})
	}
}

func CheckConversationGroupsAtomicDeleteCleanupCache(t *testing.T, manager CacheFactory) {
	for _, sibling := range []bool{true, false} {
		st := new(Store)
		Seed(t, st, "server")
		s := manager(t, st)
		before := s.Prime()
		attempt := FailCleanup(t, st, s, manager(t, st), "server", sibling)
		before.AssertUnchanged(t, s.Observe())
		saved := attempt.Retry(t, st, s)
		after := s.Observe()
		if before.Generation != after.Generation || !after.Loaded || after.Book != saved.JSON {
			t.Fatal("retry bumped profile generation or failed to install the saved book")
		}
	}
}

func CheckConversationGroupsPostgresRefusalCaches(t *testing.T, manager CacheFactory) {
	for _, mode := range []string{"reject book", "competing writer"} {
		t.Run(mode, func(t *testing.T) {
			d, obs, url := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
			st := repositorystore.New(d)
			Seed(t, st, "server")
			s := manager(t, st)
			before := s.Prime()
			original := ObservedPair(t, obs)
			if mode == "reject book" {
				drop := RejectTrip(t, obs)
				new(Trace).Edit(t, s, "PUT", Move, Trip, 500, false)
				if ObservedPair(t, obs) != original {
					t.Fatal("failed tag write changed a row")
				}
				drop()
			} else {
				won, res := BlockedMove(t, s, obs, url)
				if res.Code != 409 || ObservedPair(t, obs) != won {
					t.Fatal("failed move lost the actual winner")
				}
			}
			before.AssertUnchanged(t, s.Observe())
		})
	}
}

func CheckProfileGroupWritersRefusalCaches(t *testing.T, manager CacheFactory, workspace bool) {
	for _, w := range Writers() {
		t.Run(w.Name, func(t *testing.T) {
			if w.Path == Attention && !workspace {
				t.Skip("task-workspace not compiled")
			}
			st := new(CompositeStore)
			Seed(t, st, "server")
			SeedSideRows(t, st)
			s := manager(t, st)
			before := s.Prime()
			w.Lose(t, st, s, manager(t, st), "server")
			before.AssertUnchanged(t, s.Observe())
		})
	}
}
