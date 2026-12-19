package kb

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb/kbrel"
	"github.com/nwverse/persona/server/internal/kbwire"
)

func relationForStore(from, kind, to, origin string) kbwire.Relation {
	return kbwire.Relation{
		From: from, Kind: kind, To: to, Origin: origin,
		At: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	}
}

func TestRelationHumanPriorityAndEntityRemoval(t *testing.T) {
	st := testEngine(t, nil).Store
	agent := relationForStore("people/alice", kbwire.RelationOwns, "projects/atlas", kbwire.RelationOriginAgent)
	agent.Weight = 10
	if err := st.UpdateRelations([]kbwire.Relation{agent}, nil); err != nil {
		t.Fatal(err)
	}
	human := agent
	human.Origin = kbwire.RelationOriginHuman
	human.Weight = 1
	human.Basis = "confirmed by the owner"
	if err := st.UpdateRelations([]kbwire.Relation{human}, nil); err != nil {
		t.Fatal(err)
	}
	agent.Weight = 100
	agent.Basis = "must not replace human"
	if err := st.UpdateRelations([]kbwire.Relation{agent}, nil); err != nil {
		t.Fatal(err)
	}
	edges := st.Relations()
	if len(edges) != 1 || edges[0].Origin != kbwire.RelationOriginHuman || edges[0].Weight != 1 || edges[0].Basis != human.Basis {
		t.Fatalf("human priority failed: %+v", edges)
	}
	removed, err := st.RemoveEntityRelations([]string{"projects/atlas"})
	if err != nil || len(removed) != 1 {
		t.Fatalf("removed = %+v, %v", removed, err)
	}
	if len(st.Relations()) != 0 {
		t.Fatal("entity edge survived removal")
	}
}

func TestRelationPerFromLimitNeverEvictsHuman(t *testing.T) {
	st := testEngine(t, nil).Store
	var human []kbwire.Relation
	for i := 0; i < kbrel.MaxEdgesPerFrom; i++ {
		human = append(human, relationForStore("people/alice", kbwire.RelationDecidesFor, fmt.Sprintf("topics/t%d", i), kbwire.RelationOriginHuman))
	}
	if err := st.UpdateRelations(human, nil); err != nil {
		t.Fatal(err)
	}
	next := relationForStore("people/alice", kbwire.RelationDecidesFor, "topics/overflow", kbwire.RelationOriginAgent)
	if err := st.UpdateRelations([]kbwire.Relation{next}, nil); err == nil {
		t.Fatal("agent overflow evicted human edges")
	}

	st = testEngine(t, nil).Store
	edges := append([]kbwire.Relation(nil), human[:kbrel.MaxEdgesPerFrom-1]...)
	edges = append(edges, relationForStore("people/alice", kbwire.RelationDecidesFor, "topics/agent-old", kbwire.RelationOriginAgent))
	if err := st.UpdateRelations(edges, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateRelations([]kbwire.Relation{next}, nil); err != nil {
		t.Fatalf("agent overflow should evict the oldest agent: %v", err)
	}
	got := st.Relations()
	if len(got) != kbrel.MaxEdgesPerFrom {
		t.Fatalf("count = %d", len(got))
	}
	for _, edge := range got {
		if edge.To == "topics/agent-old" {
			t.Fatal("oldest agent edge was not evicted")
		}
	}
}

func TestRelationCacheReloadsOnMtimeAndSerializesUpdates(t *testing.T) {
	st := testEngine(t, nil).Store
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			edge := relationForStore(fmt.Sprintf("people/p%d", i), kbwire.RelationReportsTo, "people/manager", kbwire.RelationOriginAgent)
			errs <- st.UpdateRelations([]kbwire.Relation{edge}, nil)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := len(st.Relations()); got != n {
		t.Fatalf("concurrent updates produced %d edges, want %d", got, n)
	}
	raw, err := kbrel.Encode(append(st.Relations(), relationForStore("people/external", kbwire.RelationReportsTo, "people/manager", kbwire.RelationOriginAgent)))
	if err != nil {
		t.Fatal(err)
	}
	path := st.relationsPath()
	if err := writeFile(path, raw); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	if got := len(st.Relations()); got != n+1 {
		t.Fatalf("mtime reload produced %d edges, want %d", got, n+1)
	}
}

func TestRelationCacheReloadAcceptsSameTripleInDifferentSpaces(t *testing.T) {
	st := testEngine(t, nil).Store
	shared := relationForStore("people/alice", kbwire.RelationOwns, "projects/atlas", kbwire.RelationOriginAgent)
	space := shared
	space.Space = "space-a"
	if err := st.UpdateRelations([]kbwire.Relation{shared, space}, nil); err != nil {
		t.Fatal(err)
	}
	st.relations = relationCache{}
	edges, err := st.RelationsStrict()
	if err != nil || len(edges) != 2 {
		t.Fatalf("reload = %d edges, %v", len(edges), err)
	}
}

func TestAgentCannotRemoveHumanRelation(t *testing.T) {
	st := testEngine(t, nil).Store
	human := relationForStore("people/alice", kbwire.RelationOwns, "projects/atlas", kbwire.RelationOriginHuman)
	if err := st.UpdateRelations([]kbwire.Relation{human}, nil); err != nil {
		t.Fatal(err)
	}
	removal := human
	removal.Origin = kbwire.RelationOriginAgent
	if err := st.UpdateRelations(nil, []kbwire.Relation{removal}); err != nil {
		t.Fatal(err)
	}
	if got := st.Relations(); len(got) != 1 || got[0].Origin != kbwire.RelationOriginHuman {
		t.Fatalf("human edge was removed: %+v", got)
	}
}

func TestRelationsReadOnly(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	ro, err := OpenReadOnly(st.Dir)
	if err != nil {
		t.Fatal(err)
	}
	edge := relationForStore("people/a", kbwire.RelationOwns, "projects/p", kbwire.RelationOriginAgent)
	if err := ro.UpdateRelations([]kbwire.Relation{edge}, nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("update err = %v", err)
	}
	if _, err := ro.RemoveEntityRelations([]string{"projects/p"}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("remove err = %v", err)
	}
	if err := ro.RestoreRelations([]kbwire.Relation{edge}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("restore err = %v", err)
	}
}
