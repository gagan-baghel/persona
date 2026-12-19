package publicshare

import (
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/shareproof"
)

// AgentSharePrefix is the public anonymous JSON API prefix for conversation and
// agent shares.
const AgentSharePrefix = "/api/public/agent-shares/"

// IsSharePath reports whether p is any public conversation-share surface: the
// viewer page, its assets, the embedded public-share build or the JSON API.
func IsSharePath(p string) bool {
	return p == "/share" ||
		strings.HasPrefix(p, "/share/") ||
		strings.HasPrefix(p, "/share-assets/") ||
		strings.HasPrefix(p, "/public-share/") ||
		strings.HasPrefix(p, AgentSharePrefix)
}

// ExactAgentShare reports whether r is a single well-formed public JSON share
// token path (no trailing segment and no escaped path).
func ExactAgentShare(r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, AgentSharePrefix)
	return ok && r.Method == http.MethodGet && rest != "" && !strings.Contains(rest, "/") && r.URL.RawPath == ""
}

// IsAssistantShareRoute reports whether r targets the assistant-share management
// API surface.
func IsAssistantShareRoute(r *http.Request) bool {
	return r.URL.Path == "/api/v1/assistant-shares" ||
		strings.HasPrefix(r.URL.Path, "/api/v1/assistant-shares/")
}

// AnonymousAPIRequest strips caller credentials (cookies, bearer tokens, manager
// headers) before forwarding an anonymous public share read, keeping only content
// negotiation and ingress proof headers.
func AnonymousAPIRequest(r *http.Request) *http.Request {
	req := r.Clone(r.Context())
	req.Header = make(http.Header)
	for _, key := range []string{"Accept", "Accept-Language", shareproof.Header} {
		if v := r.Header.Get(key); v != "" {
			req.Header.Set(key, v)
		}
	}
	return req
}
