package local

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/usagezst/zsttest"
)

func TestLocalUsageOpencodeUnavailable(t *testing.T) {
	for _, name := range []string{"missing sqlite3", "unreadable database"} {
		t.Run(name, func(t *testing.T) {
			home := zsttest.LocalUsageHome(t)
			db := filepath.Join(home, "opencode.db")
			t.Setenv("PERSONA_OPENCODE_DB", db)
			zsttest.WriteLocalUsageFile(t, db, "invalid database contents")
			if name == "missing sqlite3" {
				old := sqliteLookPath
				sqliteResolver.Reset()
				t.Cleanup(func() { sqliteLookPath = old; sqliteResolver.Reset() })
				lookups := 0
				sqliteLookPath = func(string) (string, error) { lookups++; return "", exec.ErrNotFound }
				defer func() {
					if lookups == 0 {
						t.Error("the SQLite reader did not check for sqlite3")
					}
				}()
			} else if _, err := exec.LookPath("sqlite3"); err != nil {
				t.Skip("no sqlite3:", err)
			}
			now := time.Now()
			_, scan, err := PrepareLocalUsage(nil)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := scan(t.Context(), now.Add(-time.Hour), now); err != nil || len(got) != 0 {
				t.Fatalf("unavailable OpenCode returned %d steps and error %v", len(got), err)
			}
		})
	}
}
