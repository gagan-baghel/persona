package larkfamily

import "github.com/nwverse/persona/server/internal/proto"

// MaxCardKeys bounds the keys a single card may name, matching the root package's always-card bound so a card cannot
// smuggle an unbounded grant set.
const MaxCardKeys = 32

// FamilyCard reports a permission card naming global command-family keys. It has the same size and field constraints
// as a session Always card so a family grant cannot be broader than the session grant it generalizes.
func FamilyCard(ix proto.Interaction) bool {
	return ix.Kind == proto.IxPermission && ix.SessionID != "" && len(ix.FamilyKeys) > 0 &&
		len(ix.FamilyKeys) <= MaxCardKeys && len(ix.Fields) == 0
}

// Rememberable reports whether the card offers any "Always allow" scope the manager can persist: a session Always
// card or a global command-family card. alwaysCard is supplied by the root because that predicate also reads the
// root's key bound and card constraints.
func Rememberable(ix proto.Interaction, alwaysCard bool) bool {
	return alwaysCard || FamilyCard(ix)
}
