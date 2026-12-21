package hub

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/extwire"
)

type requestClient struct {
	Platform       string
	Version        string
	Instance       string
	ClientProtocol int
	MinHubProtocol int
	Build          int
}

func headerClient(r *http.Request) (client requestClient) {
	if !compat.HeaderConflict(r.Header, "X-Persona-Client") {
		client = parseRequestClient(compat.Header(r.Header, "X-Persona-Client"))
	}
	client.Instance = parseRequestClientInstance(r.Header.Get("X-Persona-Client-Instance"))
	return client
}

func declaredClient(r *http.Request) requestClient {
	client, ok := r.Context().Value(requestClientKey{}).(requestClient)
	if !ok { // Peer forwarding enters the authenticated API without logRequests.
		client = headerClient(r)
	}
	var query url.Values
	if r.URL.Path == "/api/v1/ws" {
		query = r.URL.Query()
		if compat.Header(r.Header, "X-Persona-Client") == "" && strings.EqualFold(query.Get("platform"), "web") {
			client.Platform = "web"
		}
	}
	number := func(header, param string) int {
		value, err := strconv.Atoi(cmp.Or(r.Header.Get(header), query.Get(param)))
		if err != nil || value < 0 {
			return 0
		}
		return value
	}
	client.ClientProtocol = number("X-Persona-Client-Protocol", "client_protocol")
	client.MinHubProtocol = number("X-Persona-Min-Hub-Protocol", "min_hub_protocol")
	client.Build = number("X-Persona-App-Build", "app_build")
	return client
}

type requestClientKey struct{}

func requestClientOf(ctx context.Context) requestClient {
	client, _ := ctx.Value(requestClientKey{}).(requestClient)
	return client
}

func (c requestClient) uiPlatform(query string) string {
	return cmp.Or(extwire.UIPlatform(query), extwire.UIPlatform(c.Platform))
}

// parseRequestClient accepts a bounded platform/version token, so headers cannot inject log lines.
func parseRequestClient(value string) requestClient {
	value = strings.TrimSpace(value)
	platform, version, ok := strings.Cut(value, "/")
	if !ok || len(value) > 128 || platform == "" || version == "" {
		return requestClient{}
	}
	for _, part := range []string{platform, version} {
		if strings.Trim(part, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._+-") != "" {
			return requestClient{}
		}
	}
	return requestClient{Platform: platform, Version: version}
}

// parseRequestClientInstance binds web REST requests to the same tab's hello.
// It is an opaque, bounded token, never a credential or a durable device ID.
func parseRequestClientInstance(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 || strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._+-") != "" {
		return ""
	}
	return value
}
