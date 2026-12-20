package kb

import (
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

func addTrashRelations(t *testing.T, e *Engine) {
	t.Helper()
	edges := []kbwire.Relation{
		relationForStore("people/person", kbwire.RelationOwns, "projects/gone", kbwire.RelationOriginHuman),
		relationForStore("projects/gone", kbwire.RelationDependsOn, "projects/other", kbwire.RelationOriginAgent),
		relationForStore("people/person", kbwire.RelationOwns, "projects/other", kbwire.RelationOriginAgent),
	}
	if err := e.Store.UpdateRelations(edges, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDeletedProjectRelationsDoNotPassToARecreatedSlug(t *testing.T) {
	e := trashFixture(t)
	addTrashRelations(t, e)
	entry, err := e.DeleteProject("gone", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(entry.Relations) != 2 {
		t.Fatalf("trash relations = %d, want 2", len(entry.Relations))
	}
	for _, edge := range e.Store.Relations() {
		if edge.From == "projects/gone" || edge.To == "projects/gone" {
			t.Fatalf("deleted edge remains: %+v", edge)
		}
	}
	if _, err := e.Apply(KindProject, "gone", Update{Name: "gone"}); err != nil {
		t.Fatal(err)
	}
	for _, edge := range e.Store.Relations() {
		if edge.From == "projects/gone" || edge.To == "projects/gone" {
			t.Fatalf("new project inherited an old edge: %+v", edge)
		}
	}
}

func TestRestoreProjectRestoresRelationsOnlyForLiveEndpoints(t *testing.T) {
	e := trashFixture(t)
	addTrashRelations(t, e)
	entry, err := e.DeleteProject("gone", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	corrupt := []byte(`{"version":1,"relations":[
		{"from":"people/person","kind":"owns","to":"projects/other","origin":"agent"},
		{"from":"projects/atlas","kind":"owns","to":"projects/core","origin":"agent"}]}`)
	if err := os.WriteFile(e.Store.relationsPath(), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	e.Store.relations = relationCache{}
	if err := removeForgottenFile(e.Store.path(KindPerson, "person", "meta.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RestoreProject(entry.ID); err != nil {
		t.Fatal(err)
	}
	var depends, ownsOther bool
	for _, edge := range e.Store.Relations() {
		if edge.Kind == kbwire.RelationDependsOn && edge.From == "projects/gone" && edge.To == "projects/other" {
			depends = true
		}
		if edge.Kind == kbwire.RelationOwns && edge.To == "projects/other" {
			ownsOther = true
		}
		if edge.To == "projects/gone" && edge.From == "people/person" {
			t.Fatalf("edge to a missing person restored: %+v", edge)
		}
	}
	if !depends || !ownsOther {
		t.Fatalf("restored edges = %+v", e.Store.Relations())
	}
}

func TestDeleteAndForgetCompleteWithCorruptRelationLedger(t *testing.T) {
	corrupt := []byte(`{"version":1,"relations":[
		{"from":"people/person","kind":"owns","to":"projects/other","origin":"agent"},
		{"from":"projects/atlas","kind":"owns","to":"projects/core","origin":"agent"}]}`)
	t.Run("delete", func(t *testing.T) {
		e := trashFixture(t)
		if err := os.WriteFile(e.Store.relationsPath(), corrupt, 0o600); err != nil {
			t.Fatal(err)
		}
		e.Store.relations = relationCache{}
		if _, err := e.DeleteProject("gone", time.Now()); err != nil {
			t.Fatalf("delete blocked by corrupt ledger: %v", err)
		}
		if edges, err := e.Store.RelationsStrict(); err != nil || len(edges) != 1 || edges[0].From != "people/person" {
			t.Fatalf("invalid entry not dropped or valid edge lost: %+v, %v", edges, err)
		}
	})
	t.Run("forget", func(t *testing.T) {
		e := testEngine(t, nil)
		if err := e.Store.PutPerson(&Person{ID: "imessage-person", Source: "imessage", Name: "Synthetic"}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(e.Store.relationsPath(), corrupt, 0o600); err != nil {
			t.Fatal(err)
		}
		e.Store.relations = relationCache{}
		if _, err := e.ForgetSource("imessage"); err != nil {
			t.Fatalf("forget blocked by corrupt ledger: %v", err)
		}
		if edges, err := e.Store.RelationsStrict(); err != nil || len(edges) != 1 || edges[0].From != "people/person" {
			t.Fatalf("invalid entry not dropped or valid edge lost: %+v, %v", edges, err)
		}
	})
}

func TestForgetSourceClearsRelationsAndDeletedPeople(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	if err := st.PutPerson(&Person{ID: "imessage-person", Source: "imessage", Name: "Synthetic Person"}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutProject(&Project{Slug: "atlas", Name: "Atlas", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutProject(&Project{Slug: "core", Name: "Core", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	edges := []kbwire.Relation{
		{From: "projects/atlas", Kind: kbwire.RelationDependsOn, To: "projects/core", Origin: kbwire.RelationOriginAgent, Source: "imessage"},
		{From: "people/imessage-person", Kind: kbwire.RelationOwns, To: "projects/atlas", Origin: kbwire.RelationOriginHuman, Source: "manual"},
	}
	if err := st.UpdateRelations(edges, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ForgetSource("imessage"); err != nil {
		t.Fatal(err)
	}
	if got := st.Relations(); len(got) != 0 {
		t.Fatalf("relations survived forgetting: %+v", got)
	}
}
