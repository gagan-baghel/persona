package freshness

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// ReadAuxiliary logs and omits an unavailable sidecar without failing deterministic journey facts. A false include
// performs no read, and the successful projection is copied into journey.Input before its single pure build.
func ReadAuxiliary(ctx context.Context, store any, todoID string, include bool, logf func(string, ...any)) []assistantwire.TodoJourneyFreshnessSignal {
	if !include {
		return nil
	}
	var out assistantwire.TodoJourney
	if err := ProjectJourney(ctx, store, todoID, &out); err != nil {
		if logf != nil {
			logf("todo %s: freshness journey projection: %v", todoID, err)
		}
		return nil
	}
	return out.FreshnessSignals
}

// ProjectJourney attaches the latest committed observations. The route calls this only for full credentials.
func ProjectJourney(ctx context.Context, store any, todoID string, out *assistantwire.TodoJourney) error {
	signals, ok := store.(interface {
		ListTodoFreshnessSignals(context.Context, string, int) ([]db.TodoFreshnessSignal, error)
	})
	if !ok || out == nil {
		return nil
	}
	rows, err := signals.ListTodoFreshnessSignals(ctx, todoID, 20)
	if err != nil {
		return err
	}
	out.FreshnessSignals = make([]assistantwire.TodoJourneyFreshnessSignal, 0, len(rows))
	for _, row := range rows {
		out.FreshnessSignals = append(out.FreshnessSignals, assistantwire.TodoJourneyFreshnessSignal{
			SourceKind: assistantwire.TodoJourneyFreshnessSourceKind(row.SourceKind), SourceRef: row.SourceRef, Summary: row.Summary,
			ObservedAt: row.ObservedAt, MaterialChangedAt: row.MaterialChangedAt,
		})
	}
	return nil
}
