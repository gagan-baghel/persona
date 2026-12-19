package knowledge

import (
	"context"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/kb"
)

// ProjectSlugsForDir is the task-directory lookup: it follows ProjectsForDir's machine/prefix rule and returns
// every matching live project for the caller's unique-slug decision.
func TestProjectSlugsForDir(t *testing.T) {
	ctx := context.Background()
	c := newKBService(t, newFakeHub())
	if got := c.ProjectSlugsForDir(ctx, "server", "/code/qa/sub"); len(got) != 0 {
		t.Fatalf("empty KB = %v", got)
	}
	e := kbEng(t, c)
	one, err := e.Apply(kb.KindProject, "QA One", kb.Update{Dirs: []string{"server:/code/qa"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.ProjectSlugsForDir(ctx, "server", "/code/qa/sub"); !slices.Equal(got, []string{one}) {
		t.Fatalf("one match = %v, want %s", got, one)
	}
	if got := c.ProjectSlugsForDir(ctx, "other", "/code/qa/sub"); len(got) != 0 {
		t.Fatalf("another machine = %v", got)
	}
	if _, err := e.Apply(kb.KindProject, "QA Two", kb.Update{Dirs: []string{"server:/code/qa"}}); err != nil {
		t.Fatal(err)
	}
	if got := c.ProjectSlugsForDir(ctx, "server", "/code/qa"); len(got) != 2 {
		t.Fatalf("two matches = %v, want both slugs for the unique decision", got)
	}
}
