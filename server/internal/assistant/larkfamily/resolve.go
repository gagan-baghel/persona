package larkfamily

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/proto"
)

// Scope names which grant scope answered a card.
const (
	ScopeSession = "session"
	ScopeFamily  = "family"
)

// Resolve answers a permission card from the session Always scope first and then the global command-family scope.
// Each scope is checked independently; a match on either answers the card. The owner-send backstop gates both: a
// card carrying an outbound-send session key is never honoured, even if its other keys match. sessionCard is the
// root's alwaysCard predicate (the component does not own that card's full constraints).
func Resolve(ctx context.Context, session SessionStore, family FamilyStore, ix proto.Interaction, sessionCard bool) (string, error) {
	if sessionCard && !CardHasSendKey(ix.AlwaysKeys) && session != nil {
		ok, err := session.AlwaysAllowed(ctx, ix.SessionID, ix.AlwaysKeys)
		if err != nil {
			return "", err
		}
		if ok {
			return ScopeSession, nil
		}
	}
	if FamilyCard(ix) && !CardHasSendKey(ix.AlwaysKeys) && family != nil {
		ok, err := family.CommandFamiliesAllowed(ctx, ix.FamilyKeys)
		if err != nil {
			return "", err
		}
		if ok {
			return ScopeFamily, nil
		}
	}
	return "", nil
}

// PersistKeep stores the grants an "Always allow" answer keeps: outbound-send keys are filtered out of the session
// scope, and the card's global families are stored in the family scope. Both scopes are attempted so a failure in one
// does not skip the other; the joined error is returned for logging.
func PersistKeep(ctx context.Context, session SessionStore, family FamilyStore, ix proto.Interaction, sessionCard bool) error {
	var errs []error
	if sessionCard {
		keys := WithoutSendKeys(ix.AlwaysKeys)
		if len(keys) > 0 && session != nil {
			if err := session.AllowAlways(ctx, ix.SessionID, ix.ToolName, keys); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if FamilyCard(ix) && family != nil {
		if err := family.AllowCommandFamilies(ctx, ix.ToolName, ix.FamilyKeys); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
