package outboundhookwire_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
)

// The domain rules for this package (docs/server/architecture.md "Domain model").
// The package declares the contract layer and is listed in
// archguard/testdata/contracts.txt.
func TestDomainRules(t *testing.T) { domainrules.Check(t) }
