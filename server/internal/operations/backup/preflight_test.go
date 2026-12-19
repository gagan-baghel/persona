package backup

import (
	"errors"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/fslock"
)

func TestControlledRestoreBudgetUsesActualDatabaseRole(t *testing.T) {
	it := newPostgresIntegration(t)
	got, err := ControlledRestoreBudget(it.ctx, it.hub, it.manager)
	if err != nil || got <= 0 {
		fatalf(t, "restore budget %d: %v", got, err)
	}
	role := "reader_" + it.hub.Database
	identifier := pgx.Identifier{role}.Sanitize()
	it.exec(t, it.hub, "CREATE ROLE "+identifier+" LOGIN NOCREATEDB")
	t.Cleanup(func() { it.exec(t, it.hub, "DROP ROLE "+identifier) })
	reader := it.hub
	parsed, err := url.Parse(reader.URL)
	if err != nil {
		fatal(t, err)
	}
	parsed.User = url.UserPassword(role, "disposable-reader")
	// The fixture also supports password-authenticated PostgreSQL.
	it.exec(t, it.hub, "ALTER ROLE "+identifier+" PASSWORD 'disposable-reader'")
	reader.URL = parsed.String()
	conn, err := it.backend.connect(it.ctx, reader, "postgres")
	if err != nil {
		fatalf(t, "reader connection: %v", err)
	}
	closeConn(it.ctx, conn)
	if _, err := ControlledRestoreBudget(it.ctx, reader); err == nil {
		fatal(t, "read-capable role without CREATEDB was admitted for restore")
	}
}

func TestControlledBackupSpaceReadsDestinationBeforeCreation(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		skip(t, "platform does not report available disk space")
	}
	dest := filepath.Join(t.TempDir(), "future-backup")
	if !ControlledBackupSpace(dest, 1) {
		fatal(t, "an empty backup destination with free disk was refused")
	}
	if ControlledBackupSpace(dest, math.MaxInt64) {
		fatal(t, "a backup larger than the filesystem was admitted")
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		fatalf(t, "space preflight created the destination or could not inspect it: %v", err)
	}
}

func TestControlledBackupSpacePrunesPartialsUnderBackupLock(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		skip(t, "platform does not report available disk space")
	}
	root := filepath.Join(t.TempDir(), "backups")
	if err := PrepareControlledBackupRoot(root); err != nil {
		fatal(t, err)
	}
	partial := filepath.Join(root, ".partial-abandoned", "db-1.dump")
	manifest := filepath.Join(root, "snapshot-complete", manifestPath)
	unrelated := filepath.Join(root, "other", ".partial-kept", "other-data")
	note := filepath.Join(root, ".partial-note")
	for _, path := range []string{partial, manifest, unrelated, note} {
		writeFixtureFile(t, path, []byte("fixture"))
	}
	link := filepath.Join(root, ".partial-link")
	if err := os.Symlink(filepath.Dir(manifest), link); err != nil {
		fatal(t, err)
	}

	// The active backup owns this lock. Its staging directory must survive until it releases the lock.
	unlock, err := fslock.LockDir(root, "")
	if err != nil {
		fatal(t, err)
	}
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()
	started, done := make(chan struct{}), make(chan bool, 1)
	go func() {
		close(started)
		done <- ControlledBackupSpace(root, math.MaxInt64)
	}()
	<-started
	select {
	case <-done:
		fatal(t, "space preflight finished while a backup held the lock")
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := os.Stat(partial); err != nil {
		fatalf(t, "space preflight removed an active partial backup: %v", err)
	}
	unlock()
	locked = false
	select {
	case enough := <-done:
		if enough {
			fatal(t, "a backup larger than the filesystem was admitted")
		}
	case <-time.After(5 * time.Second):
		fatal(t, "space preflight did not finish after the backup released the lock")
	}
	if _, err := os.Lstat(filepath.Dir(partial)); !errors.Is(err, os.ErrNotExist) {
		fatalf(t, "space preflight left an abandoned partial backup behind: %v", err)
	}
	for _, path := range []string{manifest, unrelated, note, link} {
		if _, err := os.Lstat(path); err != nil {
			fatalf(t, "space preflight removed %s: %v", filepath.Base(path), err)
		}
	}
}
