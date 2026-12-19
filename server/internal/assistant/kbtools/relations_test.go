package kbtools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kb/kbrel"
	"github.com/nwverse/persona/server/internal/kbwire"
)

func relationToolContext() context.Context {
	return kbrel.WithCaller(context.Background(), kbrel.Caller{Known: true, Space: "space-a"})
}

func seedRelationToolEntities(t *testing.T, h *fakeHost) {
	t.Helper()
	if err := h.e.Store.PutPerson(&kb.Person{ID: "alice", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	if err := h.e.Store.PutProject(&kb.Project{Slug: "atlas", Name: "Atlas", Status: "active"}); err != nil {
		t.Fatal(err)
	}
}

func callKBRelations(h *fakeHost, ctx context.Context, args string) (string, error) {
	return New(h).Tool(ctx, "kb_relations", json.RawMessage(args))
}

func callKBUpdate(h *fakeHost, ctx context.Context, args string) (string, error) {
	return New(h).Tool(ctx, "kb_update", json.RawMessage(args))
}

func TestKBUpdateRelationWriteGateIsUnconditional(t *testing.T) {
	args := `{"kind":"people","id":"alice","relations_add":[{"kind":"owns","to":"projects/atlas","basis":""}]}`
	for name, ctx := range map[string]context.Context{
		"missing caller": context.Background(),
		"unknown space":  kbrel.WithCaller(context.Background(), kbrel.Caller{Known: false}),
		"no KB write":    kbrel.WithCaller(context.Background(), kbrel.Caller{Known: true, NoKBWrite: true}),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			seedRelationToolEntities(t, h)
			if _, err := callKBRelations(h, ctx, args); err == nil {
				t.Fatal("relation write accepted")
			}
			if len(h.e.Store.Relations()) != 0 {
				t.Fatal("relation written after refusal")
			}
			if len(h.Asked()) != 0 {
				t.Fatalf("write sensitivity check ran before the caller gate: %v", h.Asked())
			}
		})
	}
}

func TestKBUpdateRelationBasisPassesThroughSensitivityText(t *testing.T) {
	args := json.RawMessage(`{"name":"Project","source":"log-author","source_urls":["https://example.invalid/doc"],"milestones":[{"title":"M1","target":"2026-12-30"}],"milestone":{"title":"M2","target":"2027-01-15"},"profile":{"facts":[{"text":"fact","sources":["src-fact"]}],"commitments":[{"text":"commit","sources":["src-commit"]}]},"relations_add":[{"basis":"sensitive basis","source":"private-source"}]}`)
	text := UpdateWriteText(args)
	for _, want := range []string{"Project", "log-author", "https://example.invalid/doc", "M1", "2026-12-30", "M2", "2027-01-15", "src-fact", "src-commit", "sensitive basis", "private-source"} {
		if !strings.Contains(text, want) {
			t.Fatalf("UpdateText omitted %q: %q", want, text)
		}
	}
	h := newHost(t)
	seedRelationToolEntities(t, h)
	h.checkErr = errors.New("sensitive")
	_, err := callKBRelations(h, relationToolContext(), `{"kind":"people","id":"alice","relations_add":[{"kind":"owns","to":"projects/atlas","basis":"sensitive basis"}]}`)
	if err == nil {
		t.Fatal("sensitive relation accepted")
	}
	if len(h.e.Store.Relations()) != 0 {
		t.Fatal("relation written after sensitivity refusal")
	}
	asked := strings.Join(h.Asked(), "\n")
	if !strings.Contains(asked, "sensitive basis") {
		t.Fatalf("CheckWrite args do not carry basis: %v", h.Asked())
	}
	// WriteInspect returning sensitive categories refuses relation writes with observable categories and saves nothing.
	h.checkErr = nil
	sensCtx := WithWriteInspect(relationToolContext(), func(string) ([]string, error) {
		return []string{"relationships"}, nil
	})
	_, err = callKBRelations(h, sensCtx, `{"kind":"people","id":"alice","relations_add":[{"kind":"owns","to":"projects/atlas","basis":"family conflict note"}]}`)
	if err == nil || !strings.Contains(err.Error(), "scene: kb_write") || !strings.Contains(err.Error(), "categories: relationships") {
		t.Fatalf("sensitive relation WriteInspect err = %v, want observable refusal", err)
	}
	if len(h.e.Store.Relations()) != 0 {
		t.Fatal("relation written after WriteInspect sensitive category refusal")
	}
}

func TestKBUpdatePureRelationsSkipEntityUpdateAndCanRemove(t *testing.T) {
	h := newHost(t)
	seedRelationToolEntities(t, h)
	path := h.e.Store.Path(kb.KindPerson, "alice", "meta.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := relationToolContext()
	out, err := callKBRelations(h, ctx, `{"kind":"people","id":"alice","relations_add":[{"kind":"owns","to":"projects/atlas","weight":4,"basis":"owner","source":"manual"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Saved relations") {
		t.Fatalf("output = %q", out)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("pure relation update rewrote the person entity")
	}
	edges := h.e.Store.Relations()
	if len(edges) != 1 {
		t.Fatalf("edges = %+v", edges)
	}
	edge := edges[0]
	if edge.Origin != kbwire.RelationOriginAgent || edge.Space != "space-a" || edge.Basis != "owner" || edge.Weight != 4 {
		t.Fatalf("stored edge = %+v", edge)
	}
	if _, err := callKBRelations(h, ctx, `{"kind":"people","id":"alice","relations_remove":[{"kind":"owns","to":"projects/atlas"}]}`); err != nil {
		t.Fatal(err)
	}
	if len(h.e.Store.Relations()) != 0 {
		t.Fatal("relation removal did not delete the edge")
	}
}

func TestRelationToolNormalizesBeforeWriting(t *testing.T) {
	for name, relation := range map[string]string{
		"self loop":       `{"kind":"depends_on","to":"projects/atlas"}`,
		"long basis":      `{"kind":"depends_on","to":"projects/core","basis":"` + strings.Repeat("x", 161) + `"}`,
		"multiline basis": `{"kind":"depends_on","to":"projects/core","basis":"one\ntwo"}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			seedRelationToolEntities(t, h)
			if err := h.e.Store.PutProject(&kb.Project{Slug: "core", Name: "Core", Status: "active"}); err != nil {
				t.Fatal(err)
			}
			args := `{"kind":"projects","id":"atlas","relations_add":[` + relation + `]}`
			if _, err := callKBRelations(h, relationToolContext(), args); err == nil {
				t.Fatal("invalid relation accepted")
			}
			if len(h.e.Store.Relations()) != 0 {
				t.Fatal("invalid relation partially written")
			}
		})
	}
}

func TestRelationGetPeopleHiddenAndOutwardStayOnOldOrder(t *testing.T) {
	h := newHost(t)
	seedRelationToolEntities(t, h)
	edge := kbwire.Relation{From: "people/alice", Kind: kbwire.RelationOwns, To: "projects/atlas", Origin: kbwire.RelationOriginHuman, Space: "secret"}
	if err := h.e.Store.UpdateRelations([]kbwire.Relation{edge}, nil); err != nil {
		t.Fatal(err)
	}
	caller := kbrel.Caller{Known: true, SpaceDenyMainRead: func(string) bool { return true }}
	ctx := kbrel.WithCaller(context.Background(), caller)
	if key, self := relationGetPeople(ctx, h.e, kb.KindProject, "atlas", false, nil); len(key) != 0 || len(self) != 0 {
		t.Fatalf("hidden key people = %v, self = %v", key, self)
	}
	if key, self := relationGetPeople(ctx, h.e, kb.KindProject, "atlas", true, nil); len(key) != 0 || len(self) != 0 {
		t.Fatalf("outward key people = %v, self = %v", key, self)
	}
	caller.Space = "secret"
	caller.SpaceDenyMainRead = nil
	ctx = kbrel.WithCaller(context.Background(), caller)
	key, _ := relationGetPeople(ctx, h.e, kb.KindProject, "atlas", false, nil)
	if len(key) != 1 || key[0] != "alice" {
		t.Fatalf("visible key people = %v", key)
	}
}
