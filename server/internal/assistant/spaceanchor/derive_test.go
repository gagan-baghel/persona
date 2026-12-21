package spaceanchor

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kb/kbrel"
	"github.com/nwverse/persona/server/internal/kbwire"
)

type fakeProjects struct {
	projects  map[string]*kb.Project
	relations []kbwire.Relation
}

func (f *fakeProjects) ProjectStrict(slug string) (*kb.Project, bool, error) {
	p, ok := f.projects[slug]
	return p, ok, nil
}
func (f *fakeProjects) RelationsStrict() ([]kbwire.Relation, error) { return f.relations, nil }
func (f *fakeProjects) Person(id string) (*kb.Person, bool) {
	return &kb.Person{ID: id, Name: "Person " + id}, true
}

type fakeMemory struct {
	decisions map[string][]kb.ProjectMemoryRecord
}

func (f *fakeMemory) ProjectMemoryForDispatch(slug string, _, _, _ int) (kb.ProjectMemoryDispatch, bool) {
	rows := f.decisions[slug]
	return kb.ProjectMemoryDispatch{Decisions: rows}, len(rows) > 0
}

func deriveFixture() (Knowledge, DeriveOptions) {
	projects := &fakeProjects{projects: map[string]*kb.Project{
		"p1": {Slug: "p1", Name: "Project One", Goal: "Launch one", Pinned: "Pinned fact one"},
		"p2": {Slug: "p2", Name: "Project Two", Goal: "Launch two"},
	}}
	return NewKnowledge(projects, &fakeMemory{decisions: map[string][]kb.ProjectMemoryRecord{}}),
		DeriveOptions{SpaceSlug: "space-a", Title: "Space A", Projects: []string{"p1", "p2"},
			DeniedElsewhere: func(context.Context, string) bool { return false },
			TodoSpace:       func(context.Context, string) (string, bool) { return "space-a", true },
			Caller:          kbrel.Caller{Space: "space-a", Known: true, SpaceDenyMainRead: func(string) bool { return false }}}
}

func TestDeriveGoalProjectsPinnedAndNeverOpen(t *testing.T) {
	knowledge, opt := deriveFixture()
	c, ok := Derive(context.Background(), knowledge, opt)
	if !ok {
		t.Fatal("no derived card")
	}
	if c.Goal != "Launch one" || c.Title != "Space A" || len(c.Projects) != 2 || c.Projects[0] != "p1" {
		t.Fatalf("card = %+v", c)
	}
	if len(c.Open) != 0 {
		t.Fatalf("derivation inferred open questions: %+v", c.Open)
	}
	if len(c.Boundaries) != 1 || c.Boundaries[0].Text != "Pinned fact one" ||
		c.Boundaries[0].Source != "projects/p1#pinned" {
		t.Fatalf("pinned boundary = %+v", c.Boundaries)
	}
}

func TestDeriveCrossSpaceDenyFailsClosed(t *testing.T) {
	knowledge, opt := deriveFixture()
	mem := knowledge.memory.(*fakeMemory)
	mem.decisions["p1"] = []kb.ProjectMemoryRecord{{ID: "d1", TodoID: "todo-a", Type: kb.ProjectMemoryDecision,
		Decision: "Sensitive decision", Verification: kb.ProjectMemoryAccepted}}
	opt.DeniedElsewhere = func(_ context.Context, project string) bool { return project == "p1" }
	c, _ := Derive(context.Background(), knowledge, opt)
	for _, b := range c.Boundaries {
		if b.Text == "Pinned fact one" || b.Text == "Sensitive decision" {
			t.Fatalf("sensitive p1 boundary leaked: %+v", b)
		}
	}
	if c.Goal != "Launch one" {
		t.Fatalf("default goal should remain the project goal: %q", c.Goal)
	}

	opt.DeniedElsewhere = nil // missing registry information is also fail-closed
	c, _ = Derive(context.Background(), knowledge, opt)
	if len(c.Boundaries) != 0 {
		t.Fatalf("nil denial lookup admitted pinned/decisions: %+v", c.Boundaries)
	}
}

func TestDeriveDecisionsOwnerAcceptedAndTodoSpaceFilter(t *testing.T) {
	knowledge, opt := deriveFixture()
	knowledge.projects.(*fakeProjects).projects["p1"].Pinned = ""
	mem := knowledge.memory.(*fakeMemory)
	mem.decisions["p1"] = []kb.ProjectMemoryRecord{
		{ID: "owner", TodoID: "todo-a", Decision: "Owner decision", Verification: kb.ProjectMemoryOwner},
		{ID: "accepted", TodoID: "todo-main", Decision: "Accepted decision", Verification: kb.ProjectMemoryAccepted},
		{ID: "other", TodoID: "todo-b", Decision: "Other space", Verification: kb.ProjectMemoryAccepted},
		{ID: "unknown", TodoID: "todo-unknown", Decision: "Unknown space", Verification: kb.ProjectMemoryAccepted},
		{ID: "agent", TodoID: "todo-a", Decision: "Agent report", Verification: kb.ProjectMemoryAgentReported},
		{ID: "empty", TodoID: "todo-a", Decision: "Empty verification", Verification: ""},
		{ID: "leader", TodoID: "todo-a", Decision: "Leader only", Verification: kb.ProjectMemoryLeader},
		{ID: "missing-todo", Decision: "No todo", Verification: kb.ProjectMemoryAccepted},
	}
	opt.TodoSpace = func(_ context.Context, id string) (string, bool) {
		switch id {
		case "todo-a":
			return "space-a", true
		case "todo-main":
			return "", true
		case "todo-b":
			return "space-b", true
		default:
			return "", false
		}
	}
	c, _ := Derive(context.Background(), knowledge, opt)
	if len(c.Boundaries) != 2 {
		t.Fatalf("boundaries = %+v, want owner + accepted main only", c.Boundaries)
	}
	if c.Boundaries[0].Text != "Owner decision" || c.Boundaries[0].Source != "todo/todo-a" ||
		c.Boundaries[1].Text != "Accepted decision" || c.Boundaries[1].Source != "todo/todo-main" {
		t.Fatalf("unexpected boundaries: %+v", c.Boundaries)
	}
	opt.CurrentDenyMainRead = true
	c, _ = Derive(context.Background(), knowledge, opt)
	if len(c.Boundaries) != 1 || c.Boundaries[0].Text != "Owner decision" {
		t.Fatalf("unscoped main todo leaked into denying space: %+v", c.Boundaries)
	}
}

func TestClipDerivedBoundaryKeepsUTF8Valid(t *testing.T) {
	got := clipDerivedBoundary(strings.Repeat("界", 100))
	if len(got) > MaxBoundaryBytes || !utf8.ValidString(got) {
		t.Fatalf("clip produced %d invalid or oversized bytes", len(got))
	}
}

func TestDeriveClipsAndBudgetsLongBoundaries(t *testing.T) {
	knowledge, opt := deriveFixture()
	projects := knowledge.projects.(*fakeProjects)
	projects.projects["p1"].Pinned = strings.Repeat("p", 1000)
	projects.projects["p1"].Goal = strings.Repeat("g", 1000)
	mem := knowledge.memory.(*fakeMemory)
	for i := 0; i < MaxBoundaries; i++ {
		id := "todo-long-" + string(rune('a'+i))
		mem.decisions["p1"] = append(mem.decisions["p1"], kb.ProjectMemoryRecord{
			ID: "decision-" + id, TodoID: id, Type: kb.ProjectMemoryDecision,
			Decision: strings.Repeat("d", 1000), Verification: kb.ProjectMemoryAccepted,
		})
	}
	c, ok := Derive(context.Background(), knowledge, opt)
	if !ok || len(c.Boundaries) == 0 {
		t.Fatalf("long boundaries produced no card: %+v", c)
	}
	for _, b := range c.Boundaries {
		if len(b.Text) > MaxBoundaryBytes {
			t.Fatalf("boundary is %d bytes, want <= %d", len(b.Text), MaxBoundaryBytes)
		}
	}
	if len(c.Goal) > MaxGoalBytes {
		t.Fatalf("goal is %d bytes", len(c.Goal))
	}
	if out, fits := Render(c, nil); !fits {
		t.Fatalf("derived card does not fit after boundary budgeting (%d bytes):\n%s", len(out), out)
	}
}

func TestDeriveRelationsCoverEveryBindingWhileProjectsListFive(t *testing.T) {
	knowledge, opt := deriveFixture()
	opt.Projects = []string{"p1", "p2", "p3", "p4", "p5", "p6"}
	knowledge.projects.(*fakeProjects).relations = []kbwire.Relation{
		{From: "projects/p1", Kind: kbwire.RelationDependsOn, To: "projects/p6"},
	}
	c, ok := Derive(context.Background(), knowledge, opt)
	if !ok || len(c.Projects) != MaxProjects {
		t.Fatalf("card projects = %+v, want five", c.Projects)
	}
	if len(c.Relations) != 1 || c.Relations[0].To != "projects/p6" {
		t.Fatalf("sixth binding must still be a legal relation endpoint: %+v", c.Relations)
	}
}

func TestDeriveRelationsVisibleEndpointsPriorityAndCap(t *testing.T) {
	knowledge, opt := deriveFixture()
	knowledge.projects.(*fakeProjects).relations = []kbwire.Relation{
		{From: "projects/p1", Kind: kbwire.RelationConsumesFrom, To: "projects/p2", Basis: "feed"},
		{From: "people/bob", Kind: kbwire.RelationDecidesFor, To: "projects/p1"},
		{From: "projects/p1", Kind: kbwire.RelationDependsOn, To: "projects/p2"},
		{From: "people/alice", Kind: kbwire.RelationOwns, To: "projects/p1"},
		{From: "projects/p1", Kind: kbwire.RelationDependsOn, To: "projects/outside"},
		{From: "people/carol", Kind: kbwire.RelationOwns, To: "projects/p1", Space: "secret"},
	}
	opt.Caller = kbrel.Caller{Space: "space-a", Known: true, SpaceDenyMainRead: func(space string) bool {
		return space == "secret"
	}}
	c, _ := Derive(context.Background(), knowledge, opt)
	if len(c.Relations) != 4 {
		t.Fatalf("relations = %+v, want four visible in-set edges", c.Relations)
	}
	want := []string{kbwire.RelationOwns, kbwire.RelationDecidesFor, kbwire.RelationDependsOn, kbwire.RelationConsumesFrom}
	for i, kind := range want {
		if c.Relations[i].Kind != kind {
			t.Fatalf("relation %d kind = %q, want %q: %+v", i, c.Relations[i].Kind, kind, c.Relations)
		}
	}
	if c.Relations[0].FromName != "Person alice" {
		t.Fatalf("display name not resolved: %+v", c.Relations[0])
	}
	for _, r := range c.Relations {
		if r.From == "projects/outside" || r.To == "projects/outside" || r.From == "people/carol" {
			t.Fatalf("excluded endpoint/visibility leaked: %+v", r)
		}
	}

	active := Card{Payload: Payload{Relations: []Relation{{From: "stored", Kind: "owns", To: "kept"}}}}
	FillRelations(context.Background(), knowledge, opt, &active)
	if len(active.Relations) != 1 || active.Relations[0].From != "stored" {
		t.Fatalf("non-empty stored relations were overwritten: %+v", active.Relations)
	}
	active.Relations = nil
	FillRelations(context.Background(), knowledge, opt, &active)
	if len(active.Relations) != 4 {
		t.Fatalf("empty stored relations were not supplemented: %+v", active.Relations)
	}
}
