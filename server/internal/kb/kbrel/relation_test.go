package kbrel

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

func testRelation(from, kind, to string) kbwire.Relation {
	return kbwire.Relation{From: from, Kind: kind, To: to, Origin: kbwire.RelationOriginAgent, At: time.Unix(100, 0).UTC()}
}

func TestRelationEndpointMatrixAndValidation(t *testing.T) {
	valid := []kbwire.Relation{
		testRelation("people/alice", kbwire.RelationOwns, "projects/atlas"),
		testRelation("people/alice", kbwire.RelationOwns, "topics/planning"),
		testRelation("people/alice", kbwire.RelationReportsTo, "people/bob"),
		testRelation("projects/atlas", kbwire.RelationDependsOn, "projects/core"),
		testRelation("projects/atlas", kbwire.RelationDependsOn, "topics/planning"),
		testRelation("projects/atlas", kbwire.RelationConsumesFrom, "projects/core"),
		testRelation("projects/atlas", kbwire.RelationOverlapsWith, "projects/core"),
		testRelation("topics/planning", kbwire.RelationOverlapsWith, "topics/research"),
		testRelation("people/alice", kbwire.RelationDecidesFor, "projects/atlas"),
		testRelation("people/alice", kbwire.RelationDecidesFor, "topics/planning"),
	}
	for _, edge := range valid {
		if _, err := Normalize(edge); err != nil {
			t.Errorf("valid %s %s %s: %v", edge.From, edge.Kind, edge.To, err)
		}
	}
	invalid := []kbwire.Relation{
		testRelation("projects/atlas", kbwire.RelationOwns, "projects/core"),
		testRelation("people/alice", kbwire.RelationReportsTo, "projects/atlas"),
		testRelation("people/alice", kbwire.RelationDependsOn, "projects/atlas"),
		testRelation("projects/atlas", kbwire.RelationConsumesFrom, "topics/planning"),
		testRelation("projects/atlas", kbwire.RelationOverlapsWith, "topics/planning"),
		testRelation("topics/planning", kbwire.RelationOverlapsWith, "projects/atlas"),
		testRelation("people/alice", kbwire.RelationDecidesFor, "people/bob"),
		testRelation("people/alice", "pipeline", "projects/atlas"),
		testRelation("people/alice", kbwire.RelationOwns, "people/alice"),
		testRelation("chats/chat", kbwire.RelationOwns, "projects/atlas"),
		testRelation("people/alice", kbwire.RelationOwns, "docs/doc"),
	}
	for _, edge := range invalid {
		if _, err := Normalize(edge); err == nil {
			t.Errorf("invalid accepted: %+v", edge)
		}
	}
	for _, origin := range []string{"", "pipeline", "Human"} {
		edge := testRelation("people/alice", kbwire.RelationOwns, "projects/atlas")
		edge.Origin = origin
		if _, err := Normalize(edge); err == nil {
			t.Errorf("origin %q accepted", origin)
		}
	}
	for _, basis := range []string{"two\nlines", strings.Repeat("x", MaxBasisBytes+1)} {
		edge := testRelation("people/alice", kbwire.RelationOwns, "projects/atlas")
		edge.Basis = basis
		if _, err := Normalize(edge); err == nil {
			t.Errorf("bad basis %q accepted", basis)
		}
	}
	edge := testRelation("people/alice", kbwire.RelationOwns, "projects/atlas")
	edge.Basis = strings.Repeat("x", MaxBasisBytes)
	if _, err := Normalize(edge); err != nil {
		t.Errorf("160-byte basis: %v", err)
	}
}

func TestOverlapNormalizesAndSortsByPriority(t *testing.T) {
	edge := testRelation("topics/zzz", kbwire.RelationOverlapsWith, "topics/aaa")
	normalized, err := Normalize(edge)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.From != "topics/aaa" || normalized.To != "topics/zzz" {
		t.Fatalf("not normalized: %+v", normalized)
	}
	old := time.Unix(1, 0)
	newer := time.Unix(2, 0)
	edges := []kbwire.Relation{
		{From: "people/a", Kind: kbwire.RelationOwns, To: "projects/p", Origin: kbwire.RelationOriginAgent, Weight: 9, At: newer},
		{From: "people/b", Kind: kbwire.RelationOwns, To: "projects/p", Origin: kbwire.RelationOriginHuman, Weight: 0, At: old},
		{From: "people/c", Kind: kbwire.RelationOwns, To: "projects/p", Origin: kbwire.RelationOriginAgent, Weight: 9, At: old},
		{From: "people/d", Kind: kbwire.RelationOwns, To: "projects/p", Origin: kbwire.RelationOriginAgent, Weight: 10, At: newer},
	}
	got := Sort(edges)
	want := []string{"people/b", "people/d", "people/a", "people/c"}
	for i, ref := range want {
		if got[i].From != ref {
			t.Fatalf("order at %d = %s, want %s", i, got[i].From, ref)
		}
	}
}

func TestLedgerRoundTripRejectsDuplicatesAndVersions(t *testing.T) {
	edges := []kbwire.Relation{testRelation("people/alice", kbwire.RelationOwns, "projects/atlas")}
	raw, err := Encode(edges)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(raw)
	if err != nil || len(decoded) != 1 {
		t.Fatalf("decode = %+v, %v", decoded, err)
	}
	if _, err := Decode([]byte(`{"version":99,"relations":[]}`)); err == nil {
		t.Fatal("unsupported version accepted")
	}
	dup := `{"version":1,"relations":[
		{"from":"people/alice","kind":"owns","to":"projects/atlas","origin":"agent"},
		{"from":"people/alice","kind":"owns","to":"projects/atlas","origin":"human"}]}`
	if _, err := Decode([]byte(dup)); err == nil {
		t.Fatal("duplicate relation accepted")
	}
}

func TestLedgerDistinguishesSpacesForSameTriple(t *testing.T) {
	shared := testRelation("people/alice", kbwire.RelationOwns, "projects/atlas")
	space := shared
	space.Space = "space-a"
	raw, err := Encode([]kbwire.Relation{shared, space})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(raw)
	if err != nil || len(decoded) != 2 {
		t.Fatalf("Decode same triple in two spaces = %d, %v", len(decoded), err)
	}
}

func TestDecodeRecoverSkipsInvalidEntry(t *testing.T) {
	raw := []byte(`{"version":1,"relations":[
		{"from":"people/alice","kind":"owns","to":"projects/atlas","origin":"agent","space":""},
		{"from":"projects/atlas","kind":"owns","to":"projects/core","origin":"agent","space":""}]}`)
	edges, skipped, err := DecodeRecover(raw)
	if err != nil || skipped != 1 || len(edges) != 1 {
		t.Fatalf("recover = %d edges, %d skipped, %v", len(edges), skipped, err)
	}
}

func TestVisibleFailsClosedAndNeverRevealsDeniedSpaces(t *testing.T) {
	shared := testRelation("people/a", kbwire.RelationOwns, "projects/p")
	shared.Space = ""
	own := shared
	own.Space = "space-a"
	other := shared
	other.Space = "space-b"
	if !Visible(nil)(shared) || Visible(nil)(own) || Visible(nil)(other) {
		t.Fatal("nil caller visibility is not shared-only")
	}
	caller := Caller{Space: "space-a", Known: true}
	visible := Visible(caller)
	if !visible(shared) || !visible(own) || visible(other) {
		t.Fatal("nil deny callback must fail closed for another space")
	}
	caller.SpaceDenyMainRead = func(space string) bool { return space == "space-b" }
	visible = Visible(&caller)
	if visible(other) {
		t.Fatal("denied space visible")
	}
	other.Space = "space-c"
	if !visible(other) {
		t.Fatal("an explicitly allowed known cross-space edge is hidden")
	}
	caller.Known = false
	if visible(other) {
		t.Fatal("unknown caller can see a cross-space edge")
	}
	if !visible(own) {
		t.Fatal("the caller's own space remains visible even when its global knowledge-space lookup is unknown")
	}
}

func TestTraverseFiltersBeforeCountsAndDoesNotReturnToRoot(t *testing.T) {
	root := "projects/p"
	edges := []kbwire.Relation{
		testRelation("people/a", kbwire.RelationOwns, root),
		testRelation("people/b", kbwire.RelationOwns, root),
		testRelation("people/hidden", kbwire.RelationOwns, root),
		testRelation("projects/dangling", kbwire.RelationDependsOn, root),
		testRelation("people/a", kbwire.RelationReportsTo, "people/manager"),
		testRelation("people/b", kbwire.RelationReportsTo, root),
	}
	visible := Visible(Caller{Known: true})
	resolve := func(ref string) (string, bool) {
		if ref == "projects/dangling" {
			return "", false
		}
		return ref, ValidRef(ref)
	}
	got := Traverse(edges, root, 2, visible, resolve, Options{FirstHop: 1, PerNode: 1, Total: 100})
	if len(got.First) != 1 {
		t.Fatalf("first = %+v, want one", got.First)
	}
	if got.More == 0 {
		t.Fatal("expected a visible first-hop omission")
	}
	for _, edge := range got.Second {
		if edge.From == root || edge.To == root {
			t.Fatalf("second hop returned to root: %+v", edge)
		}
	}
	for _, edge := range got.Edges {
		if edge.From == "people/hidden" || edge.From == "projects/dangling" {
			t.Fatalf("hidden or dangling edge leaked: %+v", edge)
		}
	}
	if len(got.Nodes) == 0 || got.Nodes[0] != root && got.Nodes[len(got.Nodes)-1] != root {
		t.Fatalf("nodes lack root: %v", got.Nodes)
	}

	withHidden := append(append([]kbwire.Relation(nil), edges...), testRelation("people/secret", kbwire.RelationOwns, root))
	withHidden[len(withHidden)-1].Space = "denied"
	caller := Caller{Known: true, SpaceDenyMainRead: func(string) bool { return true }}
	base := Traverse(edges, root, 1, Visible(caller), resolve)
	hidden := Traverse(withHidden, root, 1, Visible(caller), resolve)
	if len(base.Edges) != len(hidden.Edges) || base.More != hidden.More || len(base.Nodes) != len(hidden.Nodes) {
		t.Fatalf("hidden edge changed graph: base=%+v hidden=%+v", base, hidden)
	}
}

func TestTraverseResolvesMergedProjectsAndDeduplicates(t *testing.T) {
	root := "projects/p"
	edges := []kbwire.Relation{
		testRelation("projects/old", kbwire.RelationDependsOn, "topics/t"),
		testRelation("projects/p", kbwire.RelationDependsOn, "topics/t"),
	}
	resolve := func(ref string) (string, bool) {
		if ref == "projects/old" {
			return root, true
		}
		return ref, ValidRef(ref)
	}
	got := Traverse(edges, root, 1, Visible(nil), resolve)
	if len(got.Edges) != 1 || got.Edges[0].From != root || got.Edges[0].To != "topics/t" {
		t.Fatalf("merged duplicates were not canonicalized to one edge: %+v", got.Edges)
	}
}

func TestKeyPeopleOrderingAndLimit(t *testing.T) {
	target := "projects/p"
	edges := []kbwire.Relation{
		testRelation("people/decider", kbwire.RelationDecidesFor, target),
		testRelation("people/owner", kbwire.RelationOwns, target),
		testRelation("people/owner", kbwire.RelationReportsTo, "people/manager"),
		testRelation("people/decider", kbwire.RelationReportsTo, "people/skip"),
		testRelation("people/owner", kbwire.RelationReportsTo, "people/owner"),
	}
	got := KeyPeople(edges, target, Caller{}, 3)
	want := []string{"owner", "decider", "manager"}
	if len(got) != len(want) {
		t.Fatalf("key people = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("key people = %v, want %v", got, want)
		}
	}
	hidden := testRelation("people/hidden", kbwire.RelationOwns, target)
	hidden.Space = "other"
	edges = append(edges, hidden)
	if got := KeyPeople(edges, target, nil, 12); len(got) != 4 || got[len(got)-1] != "skip" {
		t.Fatalf("hidden person affected ranking: %v", got)
	}
}
