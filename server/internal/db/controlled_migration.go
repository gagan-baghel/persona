package db

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// MigrationSQL is the SQL connection inside a controlled migration transaction. Callbacks use it for local SQL
// and leave transaction boundaries and the migration ledger to the runner.
type MigrationSQL struct {
	tx pgx.Tx
}

func (s MigrationSQL) Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error) {
	return s.tx.Exec(ctx, query, args...)
}

func (s MigrationSQL) Query(ctx context.Context, query string, args ...any) (pgx.Rows, error) {
	return s.tx.Query(ctx, query, args...)
}

func (s MigrationSQL) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	return s.tx.QueryRow(ctx, query, args...)
}

// ControlledMigration declares one step to the next data generation. Unit IDs are stable within a track.
// RequiredMigrations are additive milestones. Transform and Assert use the same PostgreSQL transaction.
type ControlledMigration struct {
	Track              MigrationTrack
	ID                 string
	FromGeneration     int64
	CutoffVersion      int64 // Last ordinary SQL version in this catalog step's prerequisite prefix.
	RequiredMigrations []string
	Transform          func(context.Context, MigrationSQL) error
	Assert             func(context.Context, MigrationSQL) error
	standaloneManager  string
}

// ForStandaloneManager binds a copy of a step to the stopped Manager's recovery set.
func (m ControlledMigration) ForStandaloneManager(identity string) ControlledMigration {
	m.standaloneManager = identity
	return m
}

// RequirePrivateManagerDatabase checks the whole database because pg_dump and
// restore cover every schema, including Hub tables outside the Manager's path.
func RequirePrivateManagerDatabase(ctx context.Context, q queryRower) error {
	var shared bool
	err := q.QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relname = ANY($1::text[]) AND c.relkind IN ('r','p','f','v','m')
		AND left(n.nspname, 3) <> 'pg_' AND n.nspname <> 'information_schema')`, hubOnlyTables()).Scan(&shared)
	if err != nil {
		return err
	}
	if shared {
		return errors.New("controlled Manager upgrades require a separate database")
	}
	return nil
}

func (m ControlledMigration) Validate() error {
	if m.Track.part == "" || m.ID == "" || m.FromGeneration < BaselineGeneration || m.FromGeneration == math.MaxInt64 ||
		m.Transform == nil || m.Assert == nil {
		return errors.New("controlled migration requires a track, ID, predecessor generation, transform and assertion")
	}
	if m.ID == freshInstallReceiptID {
		return fmt.Errorf("controlled migration ID %q is reserved for fresh installations", m.ID)
	}
	return nil
}

// Matches determines whether the snapshot has the part-aware ledger, generation and milestones a unit requires.
func (m ControlledMigration) Matches(l MigrationLedger) bool {
	if !l.hasPart || l.Generation(m.Track) != m.FromGeneration || l.latestMigration(m.Track) == 0 {
		return false
	}
	for _, name := range m.RequiredMigrations {
		if !l.HasMigration(m.Track, name) {
			return false
		}
	}
	return true
}

// ErrMigrationPrerequisite means the locked database state does not match the declared transition.
var ErrMigrationPrerequisite = errors.New("controlled migration prerequisites are unsatisfied")

// ApplyControlledMigration is the database half of opt-in migration execution. The caller supplies installation
// permission and any required writer stop and backup before invoking it. The lock, recheck, transform, assertion and
// receipt all belong to one transaction. Supply the candidate policy only on the final step to finish ordinary SQL
// and verify writable startup. A repeat with the same unit ID and generation returns the durable receipt.
func ApplyControlledMigration(ctx context.Context, d *DB, m ControlledMigration, final *CompatibilityPolicy) (MigrationReceipt, error) {
	if err := m.Validate(); err != nil {
		return MigrationReceipt{}, err
	}
	if final != nil && final.Track != m.Track {
		return MigrationReceipt{}, ErrMigrationPrerequisite
	}
	receipt := m.receipt()
	// Use a fresh statement snapshot after waiting for a concurrent migration to commit.
	err := d.pool.txFunc(WithAcquireWait(ctx, 0), pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(ctx context.Context, tx pgx.Tx) error {
		if err := lockMigrationTx(ctx, tx); err != nil {
			return err
		}
		layout, err := readMigrationLayout(ctx, tx)
		if err != nil {
			return err
		}
		if m.standaloneManager != "" {
			identity, err := layout.identity(ctx, tx)
			if err != nil {
				return err
			}
			if identity != m.standaloneManager {
				return fmt.Errorf("%w: standalone Manager database or schema changed", ErrMigrationPrerequisite)
			}
			if err := RequirePrivateManagerDatabase(ctx, tx); err != nil {
				return err
			}
			if err := layout.useMigrationSchema(ctx, tx); err != nil {
				return err
			}
		}
		if !layout.split {
			return ErrMigrationPrerequisite
		}
		l, err := layout.read(ctx, tx)
		if err != nil {
			return err
		}
		if recorded, ok := l.Receipt(m.Track, m.ID); ok {
			if recorded != receipt {
				return fmt.Errorf("%w: unit ID already recorded at generation %d", ErrMigrationPrerequisite, recorded.Generation)
			}
			return nil
		}
		if !m.Matches(l.normalizedCopy()) {
			return ErrMigrationPrerequisite
		}
		return applyStepTx(ctx, tx, layout, &l, m, final)
	})
	if err != nil {
		return MigrationReceipt{}, fmt.Errorf("controlled migration %s/%s: %w", m.Track, m.ID, err)
	}
	return receipt, nil
}

func lockMigrationTx(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, schemaMigrationLock)
	return err
}
