package node

import (
	"os/exec"
	"time"

	"github.com/nwverse/persona/server/internal/sqlitecli"
)

var (
	codexSQLiteLookPath     = exec.LookPath
	codexSQLiteNow          = time.Now
	codexSQLiteFallbackDirs = sqlitecli.FallbackDirs
	codexSQLiteResolver     sqlitecli.Resolver
)

func codexSQLiteProgram() (string, error) {
	return codexSQLiteResolver.Resolve(codexSQLiteFallbackDirs(), codexSQLiteNow(), codexSQLiteLookPath)
}

func hideCodexSQLiteWindow(cmd *exec.Cmd) { sqlitecli.HideWindow(cmd) }

// codexSQLiteStamp names the sqlite3 the readers would run now, for caches keyed by what their sources depend on: a
// reader that becomes usable (or goes away) changes it within sqlitecli.ProgramTTL.
func codexSQLiteStamp() string {
	path, err := codexSQLiteProgram()
	if err != nil {
		return "sqlite3:none;"
	}
	return "sqlite3:" + path + ";"
}
