package ossandbox_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
	"github.com/nwverse/persona/server/internal/testkit"
)

func TestDomainRules(t *testing.T) {
	// It loads the whole module and checks every file importing this package; on the loaded test machine that took
	// 14-16 s against 6-8 s for most packages' hooks (canary rounds 98844a9e1d and 66c2695053). archguard's
	// TestDomainLayers runs the same rules over the whole tree in every run.
	testkit.Slow(t, "loads the whole module and checks every importer of this package")
	domainrules.Check(t)
}
