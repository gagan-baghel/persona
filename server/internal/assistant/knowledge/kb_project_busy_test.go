package knowledge

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/kb"
)

// FinishProjects' busy (ProjectBusy) over the projects the host's unfinished to-dos are filed under (moved from the
// root package, #22701; which to-dos count is the root's openTodoProjects, TestKBProjectBusyFollowsOpenTodos there).

// A project an unfinished to-do is filed under is busy, so FinishProjects leaves it (#9427); every other is not. While
// the to-dos cannot be read every project counts as busy.
func TestKBProjectBusyFollowsOpenWork(t *testing.T) {
	f := newFakeHub()
	f.openWork = []string{"open-work"}
	s := newKBService(t, f)
	busy := s.ProjectBusy(context.Background(), nil)
	if !busy("open-work") || busy("finished-work") || busy("other") || busy("") {
		t.Fatalf("busy: open-work %v, finished-work %v, other %v", busy("open-work"), busy("finished-work"), busy("other"))
	}
	f.mu.Lock()
	f.workErr = errors.New("database down")
	f.mu.Unlock()
	if busy := s.ProjectBusy(context.Background(), nil); !busy("other") {
		t.Fatal("a project was free while the to-dos could not be read")
	}
}

// A to-do keeps the slug it was filed under when that project is merged into another: the project it went into is busy
// and is not finished under it (#9427 review). One merged into a project that was itself merged away holds every project
// on the way, so a lookup that lands on nothing live finishes nothing on a guess.
func TestKBProjectBusyFollowsMergedProjects(t *testing.T) {
	f := newFakeHub()
	s := newKBService(t, f)
	e := kbEng(t, s)
	for _, p := range []*kb.Project{
		{Slug: "keep", Name: "Keep", Status: "active"},
		{Slug: "old", Name: "Old", Status: "merged", MergedInto: "keep"},
		{Slug: "gone", Name: "Gone", Status: "merged", MergedInto: "middle"},
		{Slug: "middle", Name: "Middle", Status: "merged", MergedInto: "last"},
		{Slug: "last", Name: "Last", Status: "merged", MergedInto: "gone"},
		{Slug: "idle", Name: "Idle", Status: "active"},
	} {
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	f.mu.Lock()
	f.openWork = []string{"old", "gone"}
	f.mu.Unlock()
	busy := s.ProjectBusy(context.Background(), e)
	for slug, want := range map[string]bool{"keep": true, "old": true, "gone": true, "middle": true, "last": true, "idle": false} {
		if got := busy(slug); got != want {
			t.Errorf("busy(%q) = %v, want %v", slug, got, want)
		}
	}
}

// The archive lane builds FinishProjects' busy every round, and live messages start a round every few seconds. A
// knowledge base with about 80 projects and a few hundred open to-dos filed under them is a real size.
const (
	busyBenchProjects = 80
	busyBenchTodos    = 300
)

func BenchmarkKBProjectBusy(b *testing.B) {
	st, err := kb.NewStore(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	e := &kb.Engine{Store: st}
	for i := range busyBenchProjects {
		p := &kb.Project{Slug: fmt.Sprintf("project-%d", i), Name: fmt.Sprintf("Project %d", i), Status: "active",
			Aliases: []string{fmt.Sprintf("alias %d a", i), fmt.Sprintf("alias %d b", i)}, OneLine: "work on a thing"}
		if i%10 == 9 {
			p.Status, p.MergedInto = "merged", fmt.Sprintf("project-%d", i-1)
		}
		if err := st.PutProject(p); err != nil {
			b.Fatal(err)
		}
	}
	f := newFakeHub()
	for i := range busyBenchTodos {
		if i%3 != 0 { // a third of them done, which the root leaves out (openTodoProjects)
			f.openWork = append(f.openWork, fmt.Sprintf("project-%d", i%(busyBenchProjects+20)))
		}
	}
	s := New(f, Options{})
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if busy := s.ProjectBusy(ctx, e); !busy("project-1") {
			b.Fatal("project-1 has open to-dos")
		}
	}
}
