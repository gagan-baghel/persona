package entrysources

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The ledger sources' test hooks (#7891): what only the root's tests take of the component, because those tests still
// run the card decisions through the whole Service (the to-do book, the directions, the settings). Each goes when the
// last root test that uses it moves into this package (docs/server/architecture.md "The assistant root package"). The
// component's own code and tests keep its unexported names; a hook production code could name by accident can never
// be deleted.

// ScopeAndMetaForTest is the projects, the tags and the expiry a decision from card ix takes. The root's
// TestCardDecisionScopeAndMetaUnit (entries_test.go) reads them.
func (c *Component) ScopeAndMetaForTest(ctx context.Context, ix proto.Interaction) (projects, tags []string, expiresAt time.Time) {
	return c.cardDecisionScopeAndMeta(ctx, ix)
}

// DecisionTTLForTest is how long a card decision is kept from its card's time, a constant. The root's card decision
// tests (entries_test.go) read it.
func (c *Component) DecisionTTLForTest() time.Duration { return cardDecisionDefaultTTL }
