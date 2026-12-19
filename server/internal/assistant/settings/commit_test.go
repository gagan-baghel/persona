package settings_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"

	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/settingshape"
)

type menuProfile struct {
	w.UILabs
	Migrated bool `json:"pinned_directions_migrated,omitempty"`
	digest   *int
}

type menuRecord = settingshape.Preserving[menuProfile]
type menuCache = settings.ProfileCache[menuRecord]

const futureProfile = `{"pinned_directions_migrated":true,"future":{"choices":[null,false,9007199254740993]}}`

func withDigest(r menuRecord, digest *int) menuRecord {
	v := r.Value()
	v.digest = digest
	return r.With(v)
}

var unread = errors.New("profile unavailable")

func editMenu(t *testing.T, ctx context.Context, cache *menuCache, st platform.Store, intent settings.MenuIntent) (settings.CommitResult, error) {
	t.Helper()
	_, result, err := settings.Update(ctx, cache, st, withDigest, func(v *menuProfile, write settings.ProfileEdit, changes *settings.ChangeSet) error {
		if !v.Migrated && settings.Conditional(write.Store()) {
			v.Migrated = true
			changes.RequireMigration()
		}
		return changes.ApplyMenu(&v.UILabs, intent)
	}, nil, nil, nil, unread, t.Logf)
	return result, err
}

func TestMenuCommit(t *testing.T) {
	cache, st := new(menuCache), new(g.CompositeStore)
	g.Put(t, st, settings.ProfileKey, json.RawMessage(futureProfile))
	g.Put(t, st, g.DigestRow, 60)
	trace := new(g.Trace)
	ctx := trace.Context(t.Context())
	off := settings.SetMenu(false, nil)
	result, err := editMenu(t, ctx, cache, st, off)
	if err != nil || result.NoOp() || !result.Menu().SavedChanged() || !result.Menu().ExplanationChanged() || result.Menu().EffectiveChanged() {
		t.Fatalf("explicit off: %+v, %v", result, err)
	}
	trace.WantCAS(t, 1, map[string]int64{settings.ProfileKey: 1}, settings.ProfileKey)
	p, at, gen := cache.Snapshot()
	if p == nil || p != cache.Fresh(false) || p.Value().MainContextMenu != w.LabOff || p.Value().digest == nil || *p.Value().digest != 60 {
		t.Fatal("commit did not publish the profile and digest together")
	}
	if raw := g.Read[map[string]json.RawMessage](t, st, settings.ProfileKey); string(raw["future"]) != `{"choices":[null,false,9007199254740993]}` {
		t.Fatalf("lost unknown members: %s", raw["future"])
	}
	trace = new(g.Trace)
	ctx = trace.Context(t.Context())
	result, err = editMenu(t, ctx, cache, st, off)
	if err != nil || !result.NoOp() || result.Menu() != (settings.MenuChanges{}) {
		t.Fatalf("repeat: %+v, %v", result, err)
	}
	unset := w.LabUnset
	result, err = editMenu(t, ctx, cache, st, settings.SetMenu(false, &unset))
	if !errors.Is(err, settings.ErrLabsConflict) || result != (settings.CommitResult{}) {
		t.Fatalf("stale repeat: %+v, %v", result, err)
	}
	trace.WantCAS(t, 0, nil)
	if q, now, generation := cache.Snapshot(); q != p || now != at || generation != gen {
		t.Fatal("repeat replaced or refreshed the cache")
	}
	result, err = editMenu(t, ctx, cache, st, settings.SetMenu(true, nil))
	if err != nil || !result.Menu().SavedChanged() || !result.Menu().EffectiveChanged() || result.Menu().ExplanationChanged() {
		t.Fatalf("off to on: %+v, %v", result, err)
	}
}

func TestMenuCommitMigrationAndStoreless(t *testing.T) {
	st, cache := new(g.Store), new(menuCache)
	for i := range 2 {
		result, err := editMenu(t, t.Context(), cache, st, settings.ResetMenu(nil))
		if err != nil || result.NoOp() != (i == 1) || result.Menu() != (settings.MenuChanges{}) || st.Puts() != 1 || !cache.Fresh(false).Value().Migrated {
			t.Fatalf("migration %d: %+v, %v, writes=%d", i, result, err, st.Puts())
		}
	}
	cache = new(menuCache)
	for i := range 2 {
		result, err := editMenu(t, t.Context(), cache, nil, settings.SetMenu(true, nil))
		if err != nil || result.NoOp() != (i == 1) || cache.Fresh(true).Value().MainContextMenu != w.LabOn {
			t.Fatalf("storeless %d: %+v, %v", i, result, err)
		}
	}
}

func TestMenuCommitRefusal(t *testing.T) {
	st, cache := new(g.Store), new(menuCache)
	if _, err := editMenu(t, t.Context(), cache, st, settings.SetMenu(false, nil)); err != nil {
		t.Fatal(err)
	}
	before := cache.Fresh(false)
	st.FailPuts(io.ErrUnexpectedEOF)
	result, err := editMenu(t, t.Context(), cache, st, settings.SetMenu(true, nil))
	_, _, pending, _ := cache.PairedRead(false)
	if _, rollback := errors.AsType[*db.SettingsRollbackError](err); !rollback || errors.Is(err, settings.ErrCommitUnknown) ||
		result != (settings.CommitResult{}) || cache.Fresh(false) != before || pending != nil {
		t.Fatalf("rollback: %+v, %v, pending=%v", result, err, pending)
	}
	st.FailPuts(nil)
	trace := &g.Trace{BeforeCAS: func() { g.Put(t, st, settings.ProfileKey, json.RawMessage(futureProfile)) }}
	result, err = editMenu(t, trace.Context(t.Context()), cache, st, settings.SetMenu(true, nil))
	p, _, pending, _ := cache.PairedRead(false)
	if !errors.Is(err, settings.ErrProfileConflict) || result != (settings.CommitResult{}) || p != before || pending != nil || cache.Fresh(false) != nil {
		t.Fatalf("conflict: %+v, %v, pending=%v", result, err, pending)
	}
	trace.WantCAS(t, 1, map[string]int64{settings.ProfileKey: 1}, settings.ProfileKey)
}

type lostMenuReply struct {
	*g.Store
	waitErr error
}

func (s lostMenuReply) CompareSettingsRevisions(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error) {
	if len(values) == 0 && s.waitErr != nil {
		return nil, false, s.waitErr
	}
	revs, saved, err := s.Store.CompareSettingsRevisions(ctx, expected, values)
	if saved && len(values) > 0 {
		return nil, false, io.ErrUnexpectedEOF
	}
	return revs, saved, err
}

func TestMenuCommitUnknown(t *testing.T) {
	st, cache := lostMenuReply{Store: new(g.Store)}, new(menuCache)
	intent := settings.SetMenu(true, nil)
	result, err := editMenu(t, t.Context(), cache, st, intent)
	p, _, pending, _ := cache.PairedRead(false)
	if !errors.Is(err, settings.ErrCommitUnknown) || !errors.Is(err, io.ErrUnexpectedEOF) || result != (settings.CommitResult{}) || p != nil || pending == nil || *pending != 0 {
		t.Fatalf("first insert: %+v, %v, pending=%v", result, err, pending)
	}
	st.waitErr = io.ErrClosedPipe
	store := func() platform.Store { return st }
	if _, ok := cache.Load(t.Context(), store, withDigest, t.Logf); ok {
		t.Fatal("read passed a failed wait")
	}
	if _, err := editMenu(t, t.Context(), cache, st, intent); !errors.Is(err, unread) {
		t.Fatalf("edit passed a failed wait: %v", err)
	}
	st.waitErr = nil
	trace := new(g.Trace)
	got, ok := cache.Load(trace.Context(t.Context()), store, withDigest, t.Logf)
	trace.WantCAS(t, 1, map[string]int64{settings.ProfileKey: 0})
	if !ok || got.Value().MainContextMenu != w.LabOn || st.Puts() != 1 {
		t.Fatal("recovery failed to read the only committed value")
	}
}

// Hold a scalar read after its snapshot and finish a paired read from the
// same generation late. Neither may replace the confirmed write.
func TestMenuCommitReadOrder(t *testing.T) {
	st := new(g.CompositeStore)
	g.Put(t, st, settings.ProfileKey, json.RawMessage(futureProfile))
	snapshot, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	trace := &g.Trace{AfterDigestRead: func() { once.Do(func() { close(snapshot); <-release }) }}
	cache := new(menuCache)
	_, _, _, publish := cache.PairedRead(false)
	done := make(chan *menuRecord, 1)
	go func() {
		p, _ := cache.Load(trace.Context(t.Context()), func() platform.Store { return st }, withDigest, t.Logf)
		done <- p
	}()
	<-snapshot
	_, err := editMenu(t, t.Context(), cache, st, settings.SetMenu(true, nil))
	current, accepted := publish(new(menuRecord))
	close(release)
	got := <-done
	if err != nil || accepted || current == nil || current.Value().MainContextMenu != w.LabOn || got != current || cache.Fresh(false) != current {
		t.Fatalf("late read displaced the commit: %v, accepted=%v", err, accepted)
	}
}
