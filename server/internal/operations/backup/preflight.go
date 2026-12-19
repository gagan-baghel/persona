package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/fslock"
)

// ControlledRestoreBudget reads database size and checks the role used by the existing restore path. That path
// creates a separate database on the primary through a maintenance connection before it restores anything.
func ControlledRestoreBudget(ctx context.Context, targets ...Target) (int64, error) {
	b := newPostgresBackend()
	var total int64
	for _, target := range targets {
		size, err := controlledRestoreBudget(ctx, b, target)
		if err != nil {
			return 0, err
		}
		total += size
	}
	return total, nil
}

func controlledRestoreBudget(ctx context.Context, b *postgresBackend, target Target) (int64, error) {
	conn, err := b.admin(ctx, target, target.Database)
	if err != nil {
		return 0, err
	}
	defer closeConn(ctx, conn)
	return restoreBudgetOn(ctx, conn, target.Database)
}

func restoreBudgetOn(ctx context.Context, conn *pgx.Conn, database string) (int64, error) {
	var size int64
	var canRestore bool
	err := conn.QueryRow(ctx, `SELECT pg_database_size(d.oid), NOT pg_is_in_recovery()
		AND current_setting('transaction_read_only') = 'off'
		AND (r.rolsuper OR (r.rolcreatedb AND pg_has_role(d.datdba, 'USAGE')))
		FROM pg_database d, pg_roles r WHERE d.datname = $1 AND r.rolname = current_user`, database).
		Scan(&size, &canRestore)
	if err != nil {
		return 0, err
	}
	if !canRestore {
		return 0, errors.New("restore requires a writable primary and a role allowed to create and rename the database")
	}
	return size, nil
}

// ControlledBackupSpace clears abandoned staging directories under the backup lock before measuring space.
// If the destination does not exist yet, measure its filesystem without creating the directory.
func ControlledBackupSpace(destination string, need int64) bool {
	if !filepath.IsAbs(destination) {
		return false
	}
	if err := checkControlledBackupRoot(destination); err != nil {
		return errors.Is(err, os.ErrNotExist) && controlledBackupSpace(destination, need)
	}
	unlock, err := fslock.LockDir(destination, "")
	if err != nil {
		return false
	}
	defer unlock()
	return removeAbandonedControlledBackups(destination) == nil && controlledBackupSpace(destination, need)
}

func controlledBackupSpace(destination string, need int64) bool {
	if !filepath.IsAbs(destination) {
		return false
	}
	for dir := destination; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if os.IsNotExist(err) && dir != filepath.Dir(dir) {
			continue
		}
		if err != nil || !info.IsDir() {
			return false
		}
		return usableBackupSpace(dir, need)
	}
}
