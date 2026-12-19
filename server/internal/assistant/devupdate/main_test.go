package devupdate

import (
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/testhome"
	"github.com/nwverse/persona/server/internal/testkit"
)

// Run with a throw-away HOME (testhome), as the root package's tests are: nothing here may write the default
// ~/.persona. Each test gets the root package's five minutes, so a test that moved here from the root (#7891) still
// fails by name when it hangs.
func TestMain(m *testing.M) {
	testkit.LimitEachTest(5 * time.Minute) // a hung test fails by name, not the run at -timeout (#24464)
	os.Exit(testhome.Main(m.Run))
}
