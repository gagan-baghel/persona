package publicshare

import "github.com/nwverse/persona/server/internal/db"

// FirstShareEligible is a read-only guess for a caller not yet bound on a hub
// with at most one owner: an ordinary full device credential would be enrolled
// by its first share. principalID is the authenticated principal's ID; role and
// kind are its credential role and persisted enrollment kind.
func FirstShareEligible(principalID, role, kind string) bool {
	return principalID != "" && db.OrdinaryOwnerCredential(role, kind)
}
