package lifecycle

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// ConditionBriefLines reads current undismissed crossings; the existing once-per-day feed remains the only delivery.
func ConditionBriefLines(ctx context.Context, store any, lang i18n.Lang) []string {
	st, ok := store.(interface {
		ListClearedTodoConditions(context.Context) ([]assistantwire.TodoConditionBrief, error)
	})
	if !ok {
		return nil
	}
	rows, err := st.ListClearedTodoConditions(ctx)
	if err != nil {
		return nil
	}
	seen := map[wireids.TodoID]bool{}
	var lines []string
	for _, row := range rows {
		if seen[row.TodoID] {
			continue
		}
		seen[row.TodoID] = true
		lines = append(lines, "• "+textfmt.Clip(textfmt.OneLine(row.Title), 100)+" — "+i18n.T(lang, "assistant-reports.condition_cleared")+" "+textfmt.Clip(textfmt.OneLine(row.Summary), 180))
	}
	return lines
}
