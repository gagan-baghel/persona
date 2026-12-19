package assistantwire

import (
	"net/http"
	"strings"
)

// SingleRoleHeader reports the trimmed value of the single X-Persona-Role
// header a request carries. present is false when no role header key exists
// (an in-process caller); valid is false when more than one value is present
// across canonical and non-canonical keys. The hub sets RoleHeader itself and
// replaces any client value, but module boundaries still reject malformed
// multi-value shapes rather than trusting one.
func SingleRoleHeader(r *http.Request) (value string, present, valid bool) {
	total := 0
	var raw string
	for k, vals := range r.Header {
		if !strings.EqualFold(k, RoleHeader) {
			continue
		}
		total += len(vals)
		if total > 1 {
			return "", true, false
		}
		if len(vals) == 1 {
			raw = vals[0]
		}
	}
	if total == 0 {
		return "", false, true
	}
	return strings.TrimSpace(raw), true, true
}
