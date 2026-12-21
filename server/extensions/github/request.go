package github

import (
	"context"
	"net/http"
	"strings"
)

// Request issues a read or a comment deletion through the account-bound transport.
// The transport owns credentials, response decoding and shared rate limits.
type Request func(ctx context.Context, method, path string, hdr http.Header, out any) (int, http.Header, error)

func (request Request) get(ctx context.Context, path string, out any) (http.Header, error) {
	_, h, err := request(ctx, http.MethodGet, path, nil, out)
	return h, err
}

// RateLimited says whether a failed request ran into a rate limit rather than being refused for good: a 429, or a 403
// that says "rate limit" (or an older GitHub Enterprise's "abuse detection"), names a Retry-After or has a quota used up
// (X-RateLimit-Remaining 0). err is the request's error, h its answer's headers.
func RateLimited(h http.Header, err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, " 429 ") || strings.Contains(message, " 403 ") &&
		(strings.Contains(message, "rate limit") || strings.Contains(message, "abuse detection") || h.Get("Retry-After") != "" || h.Get("X-RateLimit-Remaining") == "0")
}
