package infoaccess

import (
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// What the extension trust's routes use of the root package's small helpers, here so they do not reach back for them.
// Each is a copy of the root's (named after it), which keeps its own.

// roleExtension is the role header's value for an extension's token (the root's handler.go).
const roleExtension = "extension"

// userOnly answers 403 unless r is the user's own (a full-access client): an extension's token, a scoped device or
// an agent never changes who reads what (the root's extension_trust.go, #13246).
func userOnly(w http.ResponseWriter, r *http.Request) bool {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, errors.New("only the user changes this, in the app"))
		return false
	}
	return true
}

var sessionIDRe = lazyre.New(`^[A-Za-z0-9._-]{1,128}$`)

// validSessionID: id is a session id a request may name (the root's conversations.go).
func validSessionID(id string) bool { return sessionIDRe.MatchString(id) }
