package kb

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func slugsOf(ps []*Project) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Slug)
	}
	return out
}

// A session without a placement belongs to its directory's projects; a placed one to the projects it was placed in,
// in the timeline's answer and across a reload of the file; removing the placement puts the directory answer back.
func TestAgentPlacementReplacesTheDirectoryAnswer(t *testing.T) {
	e := testEngine(t, nil)
	for _, p := range []*Project{
		{Slug: "tools", Name: "Tools", Status: "active", Dirs: []string{"box:/code/work"}},
		{Slug: "refunds", Name: "Refund fixes", Status: "active", Aliases: []string{"refund status"}},
		{Slug: "old", Name: "Old", Status: "merged", MergedInto: "refunds"},
	} {
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	if got := slugsOf(e.ProjectsForAgent("box", "s1", "/code/work/sub")); len(got) != 1 || got[0] != "tools" {
		t.Fatalf("no placement: %v", got)
	}
	if _, err := e.PlaceAgent("box", "s1", []string{"nope"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
	// by name, by a merged project's slug and by alias: one project, once
	slugs, err := e.PlaceAgent("box", "s1", []string{"Refund fixes", "old", "refund status"})
	if err != nil || len(slugs) != 1 || slugs[0] != "refunds" {
		t.Fatalf("place: %v %v", slugs, err)
	}
	if got := slugsOf(e.ProjectsForAgent("box", "s1", "/code/work")); len(got) != 1 || got[0] != "refunds" {
		t.Fatalf("placed: %v", got)
	}
	if got := slugsOf(e.ProjectsForAgent("box", "s2", "/code/work")); len(got) != 1 || got[0] != "tools" {
		t.Fatalf("another session: %v", got)
	}
	if !e.HasAgentPlacements("refunds") || e.HasAgentPlacements("tools") {
		t.Fatal("HasAgentPlacements")
	}
	// a fresh store on the same directory reads the file
	st, err := NewStore(e.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	e2 := &Engine{Store: st, Logf: func(string, ...any) {}}
	if l := e2.AgentPlacements(); len(l) != 1 || l[0].SessionID != "s1" || l[0].Projects[0] != "refunds" {
		t.Fatalf("reloaded: %+v", l)
	}
	if _, err := e.PlaceAgent("box", "s1", nil); err != nil {
		t.Fatal(err)
	}
	if got := slugsOf(e.ProjectsForAgent("box", "s1", "/code/work")); len(got) != 1 || got[0] != "tools" {
		t.Fatalf("removed: %v", got)
	}
	if m, s, ok := SplitAgentPlacementID(AgentPlacementID("box", "a~b")); !ok || m != "box" || s != "a~b" {
		t.Fatalf("id: %q %q %v", m, s, ok)
	}
}

// A placement follows its project through merges however many there were, and a project that sessions were placed in
// before it was merged still counts as having placements under the project it went into.
func TestAgentPlacementFollowsMerges(t *testing.T) {
	e := testEngine(t, nil)
	const hops = 12
	for i := 0; i < hops; i++ {
		p := &Project{Slug: fmt.Sprintf("p%d", i), Name: fmt.Sprintf("P %d", i), Status: "merged", MergedInto: fmt.Sprintf("p%d", i+1)}
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []*Project{
		{Slug: fmt.Sprintf("p%d", hops), Name: "End", Status: "active"},
		{Slug: "from", Name: "From", Status: "active"},
		{Slug: "loop-a", Name: "Loop A", Status: "merged", MergedInto: "loop-b"},
		{Slug: "loop-b", Name: "Loop B", Status: "merged", MergedInto: "loop-a"},
	} {
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	end := fmt.Sprintf("p%d", hops)
	if slugs, err := e.PlaceAgent("box", "s1", []string{"p0"}); err != nil || len(slugs) != 1 || slugs[0] != end {
		t.Fatalf("a long chain: %v %v", slugs, err)
	}
	if _, err := e.PlaceAgent("box", "s1", []string{"loop-a"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a chain that leads nowhere: %v", err)
	}
	// placed in a live project that is merged afterwards: the stored slug is the old one
	if _, err := e.PlaceAgent("box", "s2", []string{"from"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(KindProject, "from", Update{MergeInto: end}); err != nil {
		t.Fatal(err)
	}
	if got := slugsOf(e.ProjectsForAgent("box", "s2", "")); len(got) != 1 || got[0] != end {
		t.Fatalf("after the merge: %v", got)
	}
	if _, err := e.PlaceAgent("box", "s1", nil); err != nil {
		t.Fatal(err)
	}
	if !e.HasAgentPlacements(end) {
		t.Fatal("HasAgentPlacements does not follow the merge")
	}
}

// A name two live projects answer to resolves the way FindProject resolves it: the project of that name before the
// one with that alias, then the more recently updated.
func TestAgentPlacementResolvesNamesLikeFindProject(t *testing.T) {
	e := testEngine(t, nil)
	now := time.Now().UTC()
	for _, p := range []*Project{
		{Slug: "a-alias", Name: "Something else", Status: "active", Aliases: []string{"Checkout"}, Updated: now},
		{Slug: "b-older", Name: "Billing", Status: "active", Aliases: []string{"money"}, Updated: now.Add(-time.Hour)},
		{Slug: "c-named", Name: "Checkout", Status: "active", Updated: now.Add(-2 * time.Hour)},
		{Slug: "d-newer", Name: "Payments", Status: "active", Aliases: []string{"money"}, Updated: now},
	} {
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	for ref, want := range map[string]string{"Checkout": "c-named", "money": "d-newer"} {
		if f := e.FindProject(ref); f == nil || f.Slug != want {
			t.Fatalf("FindProject(%q) = %+v, want %s", ref, f, want)
		}
		if slugs, err := e.PlaceAgent("box", "s1", []string{ref}); err != nil || len(slugs) != 1 || slugs[0] != want {
			t.Errorf("PlaceAgent(%q) = %v %v, want %s", ref, slugs, err, want)
		}
	}
}

// Deleting a project takes it out of the placements, so a new project of the same slug does not inherit its
// sessions; restoring it gives the placements back, except to a session placed anew in between.
func TestDeletedProjectLeavesThePlacements(t *testing.T) {
	e := testEngine(t, nil)
	for _, p := range []*Project{
		{Slug: "tools", Name: "Tools", Status: "active", Dirs: []string{"box:/code/work"}},
		{Slug: "gone", Name: "gone", Status: "active"},
		{Slug: "other", Name: "other", Status: "active"},
	} {
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	for session, projects := range map[string][]string{"s1": {"gone"}, "s2": {"gone", "other"}, "s3": {"gone"}} {
		if _, err := e.PlaceAgent("box", session, projects); err != nil {
			t.Fatal(err)
		}
	}
	entry, err := e.DeleteProject("gone", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(entry.Placed) != 3 || e.HasAgentPlacements("gone") {
		t.Fatalf("placed = %v", entry.Placed)
	}
	if _, ok := e.AgentPlacement("box", "s1"); ok {
		t.Error("a placement with no project left was kept")
	}
	// a new project takes the slug: the old sessions are not its
	if id, err := e.Apply(KindProject, "gone", Update{Name: "gone", Goal: "newer"}); err != nil || id != "gone" {
		t.Fatalf("recreate = %q, %v", id, err)
	}
	if got := slugsOf(e.ProjectsForAgent("box", "s1", "/code/work")); len(got) != 1 || got[0] != "tools" {
		t.Errorf("s1 after the slug was taken: %v", got)
	}
	if got := slugsOf(e.ProjectsForAgent("box", "s2", "/code/work")); len(got) != 1 || got[0] != "other" {
		t.Errorf("s2 after the slug was taken: %v", got)
	}
	if _, err := e.DeleteProject("gone", time.Now()); err != nil {
		t.Fatal(err)
	}
	// s3 is placed anew before the restore
	if _, err := e.PlaceAgent("box", "s3", []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RestoreProject(entry.ID); err != nil {
		t.Fatal(err)
	}
	for session, want := range map[string][]string{"s1": {"gone"}, "s2": {"other", "gone"}, "s3": {"other"}} {
		if got := slugsOf(e.ProjectsForAgent("box", session, "/code/work")); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s after the restore: %v, want %v", session, got, want)
		}
	}
}
