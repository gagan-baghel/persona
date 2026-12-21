package traytell

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// ErrHistory mirrors the manager's plan-history unavailable error.
var ErrHistory = errors.New("task plan execution history is unavailable")

// HistoryStore is the legacy full-history read contract retained by test and alternate stores.
type HistoryStore interface {
	TaskPlansMadeSince(context.Context, time.Time) ([]db.TaskPlanRow, error)
}

// Rows reads bounded history from a capable store and falls back to the legacy interface otherwise.
func Rows(ctx context.Context, store any, since time.Time, limit int) ([]db.TaskPlanRow, error) {
	history, ok := store.(HistoryStore)
	if !ok {
		return nil, ErrHistory
	}
	if windowed, ok := store.(interface {
		TaskPlansMadeSinceWindow(context.Context, time.Time, int) ([]db.TaskPlanRow, error)
	}); ok && limit > 0 {
		return windowed.TaskPlansMadeSinceWindow(ctx, since, limit)
	}
	return history.TaskPlansMadeSince(ctx, since)
}
