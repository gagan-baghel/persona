package kbgraph

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/meetingtools"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kb/kbrel"
	"github.com/nwverse/persona/server/internal/kbwire"
)

func newGraphEngine(t *testing.T) *kb.Engine {
	t.Helper()
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &kb.Engine{Store: st}
}

func putGraphProject(t *testing.T, e *kb.Engine, slug, status, mergedInto string) {
	t.Helper()
	if err := e.Store.PutProject(&kb.Project{Slug: slug, Name: slug, Status: status, MergedInto: mergedInto, Created: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
}

func putGraphPerson(t *testing.T, e *kb.Engine, id string) {
	t.Helper()
	if err := e.Store.PutPerson(&kb.Person{ID: id, Name: id}); err != nil {
		t.Fatal(err)
	}
}

func graphRelation(from, kind, to, space string) kbwire.Relation {
	return kbwire.Relation{From: from, Kind: kind, To: to, Origin: kbwire.RelationOriginAgent, Space: space, Weight: 1}
}

func graphContext() context.Context {
	return kbrel.WithCaller(context.Background(), kbrel.Caller{Known: true})
}

func runGraph(t *testing.T, ctx context.Context, e *kb.Engine, args string, outward bool) (string, error) {
	t.Helper()
	return Run(ctx, e, json.RawMessage(args), outward, nil)
}

func TestKBGraphRejectsUnavailableCallersAndBadDepth(t *testing.T) {
	e := newGraphEngine(t)
	putGraphProject(t, e, "atlas", "active", "")
	if _, err := runGraph(t, context.Background(), e, `{"entity":"projects/atlas"}`, false); err == nil {
		t.Fatal("context without caller accepted")
	}
	guest := kbrel.WithCaller(context.Background(), kbrel.Caller{Known: true, Guest: true})
	if _, err := runGraph(t, guest, e, `{"entity":"projects/atlas"}`, false); err == nil {
		t.Fatal("guest accepted")
	}
	if _, err := runGraph(t, graphContext(), e, `{"entity":"projects/atlas"}`, true); err == nil {
		t.Fatal("outward reader accepted")
	}
	room := meetingtools.WithRoomScope(graphContext())
	if _, err := runGraph(t, room, e, `{"entity":"projects/atlas"}`, false); err == nil {
		t.Fatal("meeting room accepted")
	}
	if _, err := runGraph(t, graphContext(), e, `{"entity":"projects/atlas","depth":3}`, false); err == nil {
		t.Fatal("depth 3 accepted")
	}
	if _, err := runGraph(t, graphContext(), e, `{"entity":"projects/missing"}`, false); err == nil {
		t.Fatal("missing entity accepted")
	}
}

func TestKBGraphHiddenEdgesDoNotChangeAnyByte(t *testing.T) {
	e := newGraphEngine(t)
	putGraphProject(t, e, "atlas", "active", "")
	putGraphProject(t, e, "core", "active", "")
	putGraphPerson(t, e, "alice")
	visible := []kbwire.Relation{
		graphRelation("people/alice", kbwire.RelationOwns, "projects/atlas", ""),
		graphRelation("projects/atlas", kbwire.RelationDependsOn, "projects/core", ""),
	}
	if err := e.Store.UpdateRelations(visible, nil); err != nil {
		t.Fatal(err)
	}
	caller := kbrel.Caller{Known: true, SpaceDenyMainRead: func(space string) bool { return space == "secret" }}
	ctx := kbrel.WithCaller(context.Background(), caller)
	args := `{"entity":"projects/atlas","depth":2}`
	before, err := runGraph(t, ctx, e, args, false)
	if err != nil {
		t.Fatal(err)
	}
	hidden := graphRelation("people/alice", kbwire.RelationDecidesFor, "projects/atlas", "secret")
	hidden.Weight = 100
	if err := e.Store.UpdateRelations([]kbwire.Relation{hidden}, nil); err != nil {
		t.Fatal(err)
	}
	after, err := runGraph(t, ctx, e, args, false)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("hidden edge changed output:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	var h header
	if err := json.Unmarshal([]byte(strings.SplitN(after, "\n", 2)[0]), &h); err != nil {
		t.Fatal(err)
	}
	if h.Edges != 2 || h.Entity != "projects/atlas" || h.Depth != 2 {
		t.Fatalf("header = %+v", h)
	}
}

func TestKBGraphResolvesMergedEndpointsAndFiltersDangling(t *testing.T) {
	e := newGraphEngine(t)
	for _, slug := range []string{"atlas", "core", "old"} {
		putGraphProject(t, e, slug, "active", "")
	}
	putGraphProject(t, e, "old", "merged", "atlas")
	edges := []kbwire.Relation{
		graphRelation("projects/core", kbwire.RelationDependsOn, "projects/old", ""),
		graphRelation("projects/atlas", kbwire.RelationConsumesFrom, "projects/missing", ""),
	}
	if err := e.Store.UpdateRelations(edges, nil); err != nil {
		t.Fatal(err)
	}
	out, err := runGraph(t, graphContext(), e, `{"entity":"projects/atlas"}`, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "projects/core") || strings.Contains(out, "projects/missing") || strings.Contains(out, "projects/old") {
		t.Fatalf("merged/dangling traversal:\n%s", out)
	}
}

func TestKBGraphMaxBytesCutsWholeLinesAndMarksTruncation(t *testing.T) {
	e := newGraphEngine(t)
	putGraphProject(t, e, "atlas", "active", "")
	var edges []kbwire.Relation
	for i := 0; i < 60; i++ {
		id := "person-" + strings.Repeat("x", 2) + string(rune('a'+i%26)) + "-" + string(rune('0'+i/26))
		putGraphPerson(t, e, id)
		edges = append(edges, graphRelation("people/"+id, kbwire.RelationOwns, "projects/atlas", ""))
	}
	if err := e.Store.UpdateRelations(edges, nil); err != nil {
		t.Fatal(err)
	}
	out, err := runGraph(t, graphContext(), e, `{"entity":"projects/atlas","max_bytes":1}`, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > MinMaxBytes {
		t.Fatalf("output %d bytes, limit %d", len(out), MinMaxBytes)
	}
	first := strings.SplitN(out, "\n", 2)[0]
	if !strings.Contains(first, `"truncated":true`) {
		t.Fatalf("header does not report truncation: %s", first)
	}
}

func TestKBGraphEntityPredicateIsEnforced(t *testing.T) {
	e := newGraphEngine(t)
	putGraphProject(t, e, "atlas", "active", "")
	_, err := Run(graphContext(), e, json.RawMessage(`{"entity":"projects/atlas"}`), false, func(string) bool { return false })
	if err == nil {
		t.Fatal("denied entity accepted")
	}
}
