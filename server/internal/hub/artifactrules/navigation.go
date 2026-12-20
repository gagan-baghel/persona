package artifactrules

import (
	"net/http"
	"strings"
)

// DocumentNavigation reports a top-level navigation the user made, not a prefetch or a link preview's fetch:
// only those consume a claim code.
func DocumentNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("Sec-Fetch-Dest") != "document" {
		return false
	}
	for _, hdr := range []string{"Sec-Purpose", "Purpose", "X-Purpose", "X-Moz"} {
		if strings.Contains(strings.ToLower(r.Header.Get(hdr)), "prefetch") {
			return false
		}
	}
	return true
}
