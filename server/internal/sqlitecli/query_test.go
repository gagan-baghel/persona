package sqlitecli

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A database the App has open (its -shm is there), or one not in WAL mode, is opened by its path.
func TestTargetIsThePathUnlessClosedInWALMode(t *testing.T) {
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 is unavailable")
	}
	dir := t.TempDir()
	db := filepath.Join(dir, "a b.sqlite")
	if out, err := exec.Command(sqlite, db, "CREATE TABLE x(a);").CombinedOutput(); err != nil {
		t.Fatalf("sqlite3: %v: %s", err, out)
	}
	if got := Target(db); got != db {
		t.Fatalf("rollback journal: %q", got)
	}
	if out, err := exec.Command(sqlite, db, "PRAGMA journal_mode=WAL; PRAGMA wal_checkpoint(TRUNCATE);").CombinedOutput(); err != nil {
		t.Fatalf("sqlite3: %v: %s", err, out)
	}
	os.Remove(db + "-wal")
	os.Remove(db + "-shm")
	target := Target(db)
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "file" || u.Host != "" || u.Query().Get("immutable") != "1" ||
		strings.TrimPrefix(u.Path, "/") != strings.TrimPrefix(filepath.ToSlash(db), "/") {
		t.Fatalf("closed: %q is not the immutable URI for %q: %v", target, db, err)
	}
	if out, err := exec.Command(sqlite, "-readonly", target, "SELECT count(*) FROM x;").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "0" {
		t.Fatalf("closed database is not readable: %v: %s", err, out)
	}
	os.WriteFile(db+"-shm", nil, 0o600)
	if got := Target(db); got != db {
		t.Fatalf("open: %q", got)
	}
	if got := Target(filepath.Join(dir, "missing.sqlite")); got != filepath.Join(dir, "missing.sqlite") {
		t.Fatalf("missing: %q", got)
	}
}
