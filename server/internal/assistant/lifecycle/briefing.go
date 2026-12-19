package lifecycle

import (
	"context"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// AgedAskStore is the optional database projection used by the existing aged-decision briefing.
type AgedAskStore interface {
	ListAgedLifecycleAskTodos(ctx context.Context) ([]db.TodoRow, error)
}

// AgedBriefLines returns the briefing rows for open question-to-dos marked needs_recheck or expired, formatted with the
// same one-line/100-rune clipping as the root aged-decision rows. It is a read projection for the existing digest, not
// a push and not a close operation: an unavailable store or a read error adds no rows, matching the other optional
// decision-ledger reads in that path.
func AgedBriefLines(ctx context.Context, store any) []string {
	return AgedBriefLinesExcluding(ctx, store, nil)
}

// AgedBriefLinesExcluding is AgedBriefLines minus rows whose todo id is in exclude. The root briefing already lists
// supervision reviewNeedsUser asks; the lifecycle projection can return the same ask once it is swept to
// needs_recheck/expired, so callers pass the ids already rendered to avoid a duplicate line in one briefing.
func AgedBriefLinesExcluding(ctx context.Context, store any, exclude map[string]struct{}) []string {
	st, ok := store.(AgedAskStore)
	if !ok || st == nil {
		return nil
	}
	rows, err := st.ListAgedLifecycleAskTodos(ctx)
	if err != nil {
		return nil
	}
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		if _, skip := exclude[row.ID]; skip {
			continue
		}
		lines = append(lines, "• "+textfmt.Clip(textfmt.OneLine(row.Title), 100))
	}
	return lines
}
