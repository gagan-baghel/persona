package db

import (
	"context"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
)

func (m ControlledMigration) receipt() MigrationReceipt {
	return MigrationReceipt{m.Track, m.ID, m.FromGeneration + 1}
}

// applyStepTx runs an admitted step under the caller's migration lock and transaction.
// migrateSet uses savepoints on tx, so the prefix and receipt commit or roll back together.
func applyStepTx(ctx context.Context, tx pgx.Tx, layout migrationLayout, ledger *MigrationLedger, m ControlledMigration, final *CompatibilityPolicy) error {
	receipt := m.receipt()
	file := migrationFile{upgradePrefix + receipt.UnitID, -receipt.Generation}
	return applyMigration(ctx, tx, layout.relation(), upgradePrefix+receipt.Track.part, file, func() error {
		part := m.Track.part
		var tail []migrationFile
		if m.CutoffVersion > 0 || final != nil {
			plan, err := planMigrations(migrations, []string{part})
			if err != nil {
				return err
			}
			files := plan[part]
			if err := ledger.renumberMigrations(ctx, tx, layout.relation(), files); err != nil {
				return err
			}
			end := sort.Search(len(files), func(i int) bool { return files[i].version > m.CutoffVersion })
			if err := migrateSet(ctx, tx, layout, migrations, part, files[:end], ledger.records); err != nil {
				return err
			}
			tail = files[end:]
			// Even when the whole prefix was already recorded, use its schema for the step.
			if err := layout.useMigrationSchema(ctx, tx); err != nil {
				return err
			}
		}
		sql := MigrationSQL{tx: tx}
		if err := m.Transform(ctx, sql); err != nil {
			return fmt.Errorf("transform: %w", err)
		}
		// The last controlled transaction owns startup SQL. Its assertion sees
		// the finished schema before applyMigration publishes the receipt.
		if final != nil {
			if err := migrateSet(ctx, tx, layout, migrations, part, tail, ledger.records); err != nil {
				return fmt.Errorf("ordinary migration tail: %w", err)
			}
			if err := ledger.RequireWritableAt(*final, receipt.Generation); err != nil {
				return err
			}
		}
		if err := m.Assert(ctx, sql); err != nil {
			return fmt.Errorf("assert: %w", err)
		}
		return nil
	})
}
