package categories

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/todocategory"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The catalog's rules rank a repository before a project, a project before a source and a source before the title; a
// paused category matches nothing (moved from the root's todo_categories_test.go).
func TestTodoCategoryRulePrecedence(t *testing.T) {
	settings, err := compileTodoCategorySettings(assistantwire.TodoCategorySettings{Categories: []assistantwire.TodoCategory{
		{ID: "paused", Name: "Paused", Paused: true, Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryRepository, Value: "https://github.com/example/docs"}}},
		{ID: "title", Name: "Title", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryPattern, Value: "review [0-9]+"}}},
		{ID: "inbox", Name: "Inbox", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryOrigin, Value: "inbox"}}},
		{ID: "project", Name: "Project", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryProject, Value: "Roadmap"}}},
		{ID: "repo", Name: "Repo", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryRepository, Value: "https://github.com/example/docs.git"}}},
		{ID: "second", Name: "Second", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "Review"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		want assistantwire.TodoCategoryID
		in   todoCategorySignals
	}{
		{"repo", todocategory.NewSignals("Review 123", "roadmap", "github", []string{"https://github.com/example/docs"}, true)},
		{"project", todocategory.NewSignals("Review 123", "ROADMAP", "github", nil, true)},
		{"inbox", todocategory.NewSignals("Review 123", "", "github", nil, true)},
		{"title", todocategory.NewSignals("REVIEW 123", "", "chat", nil, false)},
		{"second", todocategory.NewSignals("Review the roadmap", "", "manual", nil, false)},
		{"", todocategory.NewSignals("Book an appointment", "", "manual", nil, false)},
	} {
		if got := settings.RuleMatch(tc.in); got != tc.want {
			t.Errorf("ruleMatch(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
