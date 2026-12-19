package assistant

import (
	"fmt"
	"maps"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/kb"
)

// A to-do's project shows the knowledge base's title: a merged project's that of the one it went into; an ignored, an
// unknown or no project shows none.
func TestTodoProjectTitlesReuseLookup(t *testing.T) {
	s := newKBService(t, newFakeHub().withMachine())
	engine := kbEng(t, s)
	facts := make([]projection.Facts, 0, 8)
	want := map[string]string{}
	for index := range 8 {
		name := fmt.Sprintf("Project %d", index)
		if _, err := engine.Apply(kb.KindProject, name, kb.Update{Name: name, Kind: "long"}); err != nil {
			t.Fatal(err)
		}
		slug := kb.Slug(name)
		facts = append(facts, projection.Facts{Project: slug})
		want[slug] = name
	}
	if _, err := engine.Apply(kb.KindProject, "Old project", kb.Update{Name: "Old project", Kind: "long"}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Apply(kb.KindProject, "Old project", kb.Update{MergeInto: "Project 0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Apply(kb.KindProject, "Ignored", kb.Update{Name: "Ignored", Status: "ignored", Kind: "long"}); err != nil {
		t.Fatal(err)
	}
	facts = append(facts, facts[0], projection.Facts{Project: "old-project"}, projection.Facts{Project: "ignored"}, projection.Facts{Project: "absent"}, projection.Facts{})
	want["old-project"] = "Project 0"
	if got := s.todoProjectTitles(t.Context(), facts); !maps.Equal(got, want) {
		t.Fatalf("project titles = %v, want %v", got, want)
	}
}

// A main handover moves only the replaced main conversation's tasks: those another conversation dispatched stay.
func TestMainHandoverLeavesUnrelatedTodos(t *testing.T) {
	s := newKBService(t, newFakeHub().withMachine())
	s.todos.loaded = true
	s.todos.todos = map[string]*Todo{}
	for index := range 32 {
		id := fmt.Sprintf("task-%d", index)
		s.todos.todos[id] = &Todo{ID: id, Origin: "side", Supervision: &Supervision{Reviews: make([]TaskReview, 4)}}
	}
	if moved := s.handOverMainTasks(t.Context(), "former", "current"); moved != 0 {
		t.Fatalf("handover moved %d unrelated tasks", moved)
	}
}

func TestTreeTodosCopyReviewHistoryOnce(t *testing.T) {
	if !isolated(t) {
		return
	}
	s := withKnowledge(&Service{})
	row := &Todo{ID: "task", Supervision: &Supervision{Reviews: make([]TaskReview, 24)}}
	for index := range row.Supervision.Reviews {
		row.Supervision.Reviews[index].Checks = []ReviewCheck{{Criterion: "Check the result", Met: true}}
	}
	s.todos.todos = map[string]*Todo{row.ID: row}
	snapshot := testing.AllocsPerRun(10, func() { copyTodoLocked(row) })
	tree := testing.AllocsPerRun(10, func() { s.treeTodos() })
	t.Logf("review history: one snapshot %.0f allocs, direction tree %.0f allocs", snapshot, tree)
	if tree > snapshot+12 {
		t.Fatalf("direction tree allocations exceed one review snapshot: %.0f vs %.0f", tree, snapshot)
	}
	shown := s.treeTodos()[0]
	if len(shown.Supervision.Reviews) != 24 || !shown.Supervision.Reviews[0].Checks[0].Met {
		t.Fatal("the direction tree lost review history")
	}
	shown.Supervision.Reviews[0].Checks[0].Met = false
	if !row.Supervision.Reviews[0].Checks[0].Met {
		t.Fatal("the tree's result aliases the stored review history")
	}
}
