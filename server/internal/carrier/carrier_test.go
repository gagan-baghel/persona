package carrier_test

import (
	"runtime"
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
	"github.com/nwverse/persona/server/internal/depguard"
)

func TestDomainRules(t *testing.T) { domainrules.Check(t) }

// Check the link graph, including dependencies the carrier and SDK import indirectly.
func TestIndependentDependencies(t *testing.T) {
	for _, dir := range []string{".", "../../cmd/persona-carrier", "../component"} {
		t.Run(dir, func(t *testing.T) {
			for _, dep := range depguard.Deps(t, dir, runtime.GOOS, runtime.GOARCH) {
				for _, forbidden := range []string{"internal/assistant", "internal/extmgr", "internal/ai"} {
					if depguard.Under(dep, forbidden) {
						t.Errorf("%s links %s", dir, dep)
					}
				}
			}
		})
	}
}
