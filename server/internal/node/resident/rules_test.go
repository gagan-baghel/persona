package resident_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
)

// The domain rules for this application-layer package (docs/server/architecture.md "Domain model").
func TestDomainRules(t *testing.T) { domainrules.Check(t) }
