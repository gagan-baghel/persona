package notifylog

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
)

// What the notifications log uses of the root package's small helpers, here so it does not reach back for them. Each
// is a copy of the root's (named after it), which keeps its own.

const (
	// reportSlack is how long before its turn started a scheduled run or notice may have been sent (the node starts
	// the turn after the send is answered, a resumed conversation a little later; the root's fleet_push.go).
	reportSlack = 2 * time.Minute
	// reportLead is how long after the turn started its send may still be noted (a new conversation is working before
	// it is answered; the root's fleet_push.go).
	reportLead = 30 * time.Second
)

// randomHex is n random bytes in hex (the root's service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// userOnly answers 403 unless r is the user's own (a full-access client): an extension's token, a scoped device or
// an agent never changes who reads what (the root's extension_trust.go, #13246).
func userOnly(w http.ResponseWriter, r *http.Request) bool {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, errors.New("only the user changes this, in the app"))
		return false
	}
	return true
}
