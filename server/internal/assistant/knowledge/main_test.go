package knowledge

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
	"github.com/nwverse/persona/server/internal/testhome"
	"github.com/nwverse/persona/server/internal/testkit"
)

// The tests that need Postgres (the sent-as-user ledger's, kb_sent_test.go) run on a database of their own (dbtest,
// #583); without PERSONA_TEST_DATABASE_URL they skip. Run with a throw-away HOME (testhome), as the root package's tests
// are: nothing here may write the default ~/.persona. Each test gets the root package's five minutes, so a test that
// moved here from the root still fails by name when it hangs.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == knowledgeuihost.ModuleID {
		run, ok := builtinext.LookupProgram(knowledgeuihost.ModuleID)
		if !ok || run(context.Background(), "test") != nil {
			os.Exit(1)
		}
		return
	}
	testkit.LimitEachTest(5 * time.Minute) // a hung test fails by name, not the run at -timeout (#24464)
	os.Exit(testhome.Main(func() int { return dbtest.Main(m) }))
}

// newMigratedDatabase is a database of its own next to the test's with sets' migrations applied, a copy of a template
// migrated once per test binary (the root's owndb_test.go). When the test ends it goes back for the binary's next test
// (dbtest.Return): emptied once it is found to be what a fresh copy is, or dropped.
func newMigratedDatabase(t testing.TB, sets db.Sets) string {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	migratedTemplates.Lock()
	tpl, ok := migratedTemplates.dbs[sets]
	if !ok {
		url, err := dbtest.Template(ctx, base)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d, err := db.Open(ctx, url, sets)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d.Close()
		tpl = db.DatabaseName(url)
		migratedTemplates.dbs[sets] = tpl
	}
	migratedTemplates.Unlock()
	url, err := dbtest.Copy(ctx, base, tpl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := dbtest.Return(dbtest.ForTest(ctx, t.Name()), base, url); err != nil {
			t.Logf("dbtest: database not reused: %v", err)
		}
	})
	return url
}

var migratedTemplates = struct {
	sync.Mutex
	dbs map[db.Sets]string
}{dbs: map[db.Sets]string{}}
