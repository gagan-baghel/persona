package topics

import (
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/testhome"
	"github.com/nwverse/persona/server/internal/testkit"
)

// The tests that need Postgres (the organization's failures and backoffs on a real board, moved from the root) run on
// a database of their own (dbtest, #583); without PERSONA_TEST_DATABASE_URL they skip. Run with a throw-away HOME
// (testhome), as the root package's tests are: nothing here may write the default ~/.persona. Each test gets the root
// package's five minutes, so a test that moved here from the root still fails by name when it hangs.
func TestMain(m *testing.M) {
	testkit.LimitEachTest(5 * time.Minute) // a hung test fails by name, not the run at -timeout (#24464)
	os.Exit(testhome.Main(func() int { return dbtest.Main(m) }))
}
