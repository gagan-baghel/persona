package db

import (
	"context"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func (database *DB) AcceptNotifyOccurrence(ctx context.Context, manager, installation string, key wire.NotifyOccurrenceKey) (bool, error) {
	tag, err := database.pool.Exec(ctx, `WITH accepted AS (
		INSERT INTO notify_occurrences (manager, installation, occurrence_key)
		VALUES ($1,$2,$3) ON CONFLICT DO NOTHING RETURNING manager
	) INSERT INTO handed_over (manager, id)
		SELECT manager, $4 FROM accepted ON CONFLICT DO NOTHING`, manager, installation, key, extwire.NotifyHandOverID(installation, key))
	return tag.RowsAffected() == 1, err
}
