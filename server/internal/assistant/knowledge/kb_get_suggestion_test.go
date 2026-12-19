package knowledge

import (
	"testing"

	"github.com/nwverse/persona/server/internal/kb"
)

func TestAppendEntitySuggestionsHonorsAccessPredicate(t *testing.T) {
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutProject(&kb.Project{Slug: "alpha", Name: "Alpha", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	e := &kb.Engine{Store: st}
	hint := appendEntitySuggestions(e, kb.KindProject, "alpha", "", false, func(string) bool { return false })
	if hint != "" {
		t.Fatalf("denied entity was suggested: %q", hint)
	}
}
