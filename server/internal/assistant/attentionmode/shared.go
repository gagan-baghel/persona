package attentionmode

import (
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
)

// What the attention mode uses of the root package's small helpers, here so it does not reach back for them. Each is
// a copy of the root's (named after it), which keeps its own.

// userOnly answers 403 unless r is the user's own (a full-access client): an extension's token, a scoped device or
// an agent never changes who reads what (the root's extension_trust.go, #13246).
func userOnly(w http.ResponseWriter, r *http.Request) bool {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, errors.New("only the user changes this, in the app"))
		return false
	}
	return true
}
