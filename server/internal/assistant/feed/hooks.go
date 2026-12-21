package feed

import (
	"context"

	"github.com/nwverse/persona/server/internal/db"
)

// The feed's test hooks (#7891): what only the root's tests take of the component, because those tests still run the
// cards' history through the whole Service. Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The component's own code and tests keep its unexported
// names; a hook production code could name by accident can never be deleted.

// ExtensionHiddenCards is extensionHiddenCards, which cards of recs an extension's token is not shown, for the root's
// reversible_settings_test.go (a Just me decision's card is hidden).
func (s *Component) ExtensionHiddenCards(ctx context.Context, ext bool, recs []db.InteractionRecord) []bool {
	return s.extensionHiddenCards(ctx, ext, recs)
}
