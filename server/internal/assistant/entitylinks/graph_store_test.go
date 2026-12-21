package entitylinks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func TestConcurrentGraphEdits(t *testing.T) {
	_, h := newFake(t)
	checkConcurrentEdits(t, h)
}

// Each writer adds one resource and attaches two links in a single batch.
// Every snapshot must account for exactly one revision per successful edit.
func checkConcurrentEdits(t *testing.T, hosts ...Host) {
	t.Helper()
	const writers = 8
	ctx := t.Context()
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range writers {
		c := New(hosts[i%len(hosts)])
		wg.Go(func() {
			<-start
			id := proto.ResourceEntityID(fmt.Sprintf("doc-%d", i))
			if _, _, err := c.upsertEntityResource(ctx, proto.ResourceEntity{ID: id, Title: "Doc"}); err != nil {
				t.Error(err)
				return
			}
			if _, err := c.AttachStartLinks(ctx, "session:box/start", []proto.EntityLinkInput{
				{Peer: proto.ResourceEntityRef(id)}, {Peer: "ext:board/card", Relation: proto.EntityLinkReferences},
			}); err != nil {
				t.Error(err)
				return
			}
			g, err := c.readEntityGraph(ctx)
			if err != nil || len(g.doc.Links)%2 != 0 || g.state.Revision != int64(len(g.doc.Resources)+len(g.doc.Links)/2) {
				t.Errorf("inconsistent snapshot at revision %d: %d resources, %d links, %v", g.state.Revision, len(g.doc.Resources), len(g.doc.Links), err)
			}
		})
	}
	close(start)
	wg.Wait()
	v, err := New(hosts[0]).listEntityLinks(ctx, "", "", "", "")
	if err != nil || v.Revision != 2*writers || len(v.Resources) != writers || len(v.Links) != 2*writers {
		t.Fatalf("graph after concurrent edits: %+v, %v", v, err)
	}
}

func TestPostgresGraphEditsAcrossPoolsAndRollback(t *testing.T) {
	url := pooltest.Migrated(t, db.ManagerSet, true)
	a, observer, _ := pooltest.OpenObserved(t, url)
	b, _, _ := pooltest.OpenObserved(t, url)
	c, first := newFake(t)
	_, second := newFake(t)
	first.SetStore(repositorystore.New(a))
	second.SetStore(repositorystore.New(b))
	checkConcurrentEdits(t, first, second)

	// Either token can change independently of the public revision.
	ctx := t.Context()
	for _, key := range []string{entityGraphSettingKey, entityGraphStateKey} {
		stale, err := c.readEntityGraph(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := observer.Exec(ctx, `UPDATE settings SET value = value WHERE key = $1`, key); err != nil {
			t.Fatal(err)
		}
		if _, saved, err := a.CompareSettingsRevisions(ctx, stale.revisions, stale.settings()); err != nil || saved {
			t.Fatalf("stale %s: saved %v, error %v", key, saved, err)
		}
	}

	// The state row sorts second. Rejecting it must also roll back the graph update.
	before, err := c.readEntityGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := observer.Exec(ctx, `ALTER TABLE settings ADD CONSTRAINT reject_state CHECK (key <> 'entities.graph.state') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if rev, err := c.deleteEntityResource(ctx, "doc-0"); err == nil || rev != 0 {
		t.Fatalf("rejected edit returned revision %d, error %v", rev, err)
	}
	after, err := New(second).readEntityGraph(ctx)
	if err != nil || before.state != after.state || !maps.Equal(before.revisions, after.revisions) ||
		!slices.Equal(before.doc.Resources, after.doc.Resources) || !slices.Equal(before.doc.Links, after.doc.Links) {
		t.Fatalf("rejected edit changed the graph: %+v, %v", after, err)
	}
}

// Run a competing edit immediately after a snapshot, before its caller can commit.
type interleavedStore struct {
	*platformtest.MemStore
	afterRead func()
	reads     int
}

func (s *interleavedStore) SettingsWithRevisions(ctx context.Context, out map[string]any) (map[string]int64, error) {
	revs, err := s.MemStore.SettingsWithRevisions(ctx, out)
	s.reads++
	if s.reads == 1 {
		s.afterRead()
	}
	return revs, err
}

func TestConflictReplaysEditAndRechecksBatch(t *testing.T) {
	ctx := t.Context()
	c, h := newFake(t)
	other, peer := newFake(t)
	mem := h.MemStore()
	peer.SetStore(mem)
	st := &interleavedStore{MemStore: mem, afterRead: func() {
		if _, _, err := other.upsertEntityResource(ctx, proto.ResourceEntity{ID: "peer", Title: "Peer"}); err != nil {
			t.Fatal(err)
		}
	}}
	h.SetStore(st)
	_, rev, err := c.upsertEntityResource(ctx, proto.ResourceEntity{ID: "local", Title: "Local"})
	if err != nil || rev != 2 || st.reads != 2 {
		t.Fatalf("first insert conflict: revision %d, reads %d, error %v", rev, st.reads, err)
	}

	st.reads = 0
	st.afterRead = func() {
		if _, err := other.deleteEntityResource(ctx, "peer"); err != nil {
			t.Fatal(err)
		}
	}
	links, err := c.AttachStartLinks(ctx, "session:box/start", []proto.EntityLinkInput{{Peer: "resource:local"}, {Peer: "resource:peer"}})
	if !errors.Is(err, ErrNotFound) || len(links) != 0 || st.reads != 2 {
		t.Fatalf("batch after concurrent delete: %v, %v, reads %d", links, err, st.reads)
	}
	g, err := other.readEntityGraph(ctx)
	if err != nil || g.state.Revision != 3 || len(g.doc.Links) != 0 || len(g.doc.Resources) != 1 || g.doc.Resources[0].ID != "local" {
		t.Fatalf("refused batch changed graph: %+v, %v", g, err)
	}
}

func TestScopedResourcesUseOneSnapshot(t *testing.T) {
	ctx := t.Context()
	c, h := newFake(t)
	if _, _, err := c.upsertEntityResource(ctx, proto.ResourceEntity{ID: "private", Title: "Private"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.upsertEntityLink(ctx, proto.EntityLink{ID: "hidden", From: "session:box/unlisted", To: "resource:private"}); err != nil {
		t.Fatal(err)
	}
	other, peer := newFake(t)
	peer.SetStore(h.Store())
	st := &interleavedStore{MemStore: h.MemStore(), afterRead: func() {
		if _, err := other.deleteEntityLink(ctx, "hidden"); err != nil {
			t.Fatal(err)
		}
	}}
	h.SetStore(st)
	w := requestAs(h, "scoped", http.MethodGet, "/api/v1/entities/resources", "")
	var v proto.EntityResourcesView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK || v.Revision != 2 || len(v.Resources) != 0 || st.reads != 1 {
		t.Fatalf("scoped response %d %s, %v, reads %d", w.Code, w.Body, err, st.reads)
	}
}

func TestGraphStoreFailuresDoNotWrite(t *testing.T) {
	c, h := newFake(t)
	mem := h.MemStore()
	fail := errors.New("storage failed")
	write := func() {
		t.Helper()
		_, rev, err := c.upsertEntityResource(t.Context(), proto.ResourceEntity{ID: "doc", Title: "Doc"})
		if !errors.Is(err, fail) || rev != 0 || mem.Puts() != 0 {
			t.Fatalf("failed edit: revision %d, error %v, writes %d", rev, err, mem.Puts())
		}
	}
	for _, key := range []string{entityGraphSettingKey, entityGraphStateKey} {
		mem.FailKey(key, fail)
		write()
		mem.FailKey(key, nil)
	}
	mem.FailPuts(fail)
	write()
}

type conflictingStore struct {
	*platformtest.MemStore
	attempts int
}

func (s *conflictingStore) CompareSettingsRevisions(context.Context, map[string]int64, map[string]any) (map[string]int64, bool, error) {
	s.attempts++
	return nil, false, nil
}

func TestPersistentGraphConflictIsBounded(t *testing.T) {
	_, h := newFake(t)
	st := &conflictingStore{MemStore: h.MemStore()}
	h.SetStore(st)
	w := request(h, http.MethodPut, "/api/v1/entities/resources/doc", `{"title":"Doc"}`)
	if w.Code != http.StatusConflict || st.attempts != graphWriteAttempts || st.Puts() != 0 {
		t.Fatalf("status %d, attempts %d, writes %d", w.Code, st.attempts, st.Puts())
	}
}
