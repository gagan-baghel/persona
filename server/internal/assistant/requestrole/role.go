// Package requestrole is what a request's role header says about who is asking: a device that may do everything, or
// an answer-only one (a watch). The assistant's root package and four of its components read the header the same way,
// so it is one function here rather than a method on each component's Host and a copy in a fifth (#24453). A tool
// call's context says the same of the conversation asking: whether it is not the owner's (notowner.go).
//
// It computes from the request's own header or context, so it is a library: it does nothing of its own for an
// application layer to show (docs/server/architecture.md "Layers").
//
//persona:layer library
package requestrole

import (
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// roleFull is a device that may do everything (an answer-only watch may not), as the root's handler.go names it.
const roleFull = "full"

// roleExtension is an extension's token (assistantwire.RoleHeader), as the root's handler.go names it.
const roleExtension = "extension"

// Full: the request came from a device that may do everything (assistantwire.RoleHeader; none: a test's own request).
func Full(r *http.Request) bool {
	role := r.Header.Get(assistantwire.RoleHeader)
	return role == "" || role == roleFull
}

// Extension: the request came from an extension token relayed by the hub (assistantwire.RoleHeader).
func Extension(r *http.Request) bool {
	return r.Header.Get(assistantwire.RoleHeader) == roleExtension
}

// ErrAnswerOnly is what a route that only the user's own full device may use answers anyone else (403), an answer-only
// watch among them.
var ErrAnswerOnly = i18n.ErrEnglish("inbox-errors.answer_only")

// OwnFullDevice: r was relayed from one of the user's own registered full devices, never a hub master token, a pairing
// token, an extension or an answer-only device. A test's own request without the role header passes unless it names
// an extension.
func OwnFullDevice(r *http.Request) bool {
	role := r.Header.Get(assistantwire.RoleHeader)
	if role == "" {
		return r.Header.Get(assistantwire.ExtensionHeader) == ""
	}
	return role == roleFull &&
		strings.TrimSpace(r.Header.Get(assistantwire.DeviceIDHeader)) != "" &&
		r.Header.Get(assistantwire.ExtensionHeader) == ""
}
