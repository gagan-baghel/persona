package prompts

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Prompt golden for assistant/page_routine_run.md, English single-source whatever the owner's language.
func TestGoldenPageRoutineRun(t *testing.T) {
	samples := []struct {
		name string
		data PageRoutineRun
	}{
		{
			name: "number",
			data: PageRoutineRun{
				PageID: "pg_0123456789abcdef", Title: "Cloud Spend",
				Question: "Monthly cloud spend", Display: "number", Unit: "USD", ItemTypes: `{"total":"metric"}`,
			},
		},
		{
			name: "status",
			data: PageRoutineRun{
				PageID: "pg_0123456789abcdef", Title: "CI Status",
				Question: "Is main green?", Display: "status",
			},
		},
		{
			name: "table",
			data: PageRoutineRun{
				PageID: "pg_0123456789abcdef", Title: "Open PRs",
				Question: "PRs waiting for review", Display: "table", Columns: []string{"PR", "Author", "Age"},
			},
		},
		{
			name: "view_only",
			data: PageRoutineRun{
				PageID: "pg_0123456789abcdef", Title: "Sprint Board", ItemTypes: `{"streak":"metric"}`,
			},
		},
		{
			name: "charts",
			data: PageRoutineRun{
				PageID: "pg_0123456789abcdef", Title: "Cloud Spend", ItemTypes: `{"budget":"progress","spend":"chart","top":"table"}`,
			},
		},
	}
	var b strings.Builder
	for i, s := range samples {
		if i > 0 {
			b.WriteString("\n---\n")
		}
		fmt.Fprintf(&b, "[%s]\n%s", s.name, RenderPageRoutineRun(s.data))
	}
	assertGoldenFile(t, filepath.Join("..", "assistant", "testdata", "prompts", "page_routine_run.golden"), b.String())
}
