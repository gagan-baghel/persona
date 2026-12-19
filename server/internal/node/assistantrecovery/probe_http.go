package assistantrecovery

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/nwverse/persona/server/internal/modelhttp"
)

// HTTPDoer sends a probe request. *http.Client satisfies it; the node shell injects its timeout-bounded client.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// ProbeGateway sends a one-token Anthropic Messages request to a gateway and reports whether the model is served and
// has quota right now. Only a 2xx answers true: a 429/5xx, a 404, an auth failure, a connection error or a malformed
// base URL all fail closed. customHeaders are the parsed launcher custom headers; rawHeaders is the original header
// document used for the OpenCode session header. The node shell owns the HTTP client and header parsing.
func ProbeGateway(ctx context.Context, base, key, model, rawHeaders string, customHeaders map[string]string, doer HTTPDoer) bool {
	root, err := RootURL(base)
	if err != nil || model == "" || key == "" {
		return false
	}
	body, _ := json.Marshal(map[string]any{
		"model": model, "max_tokens": 1,
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, MessagesURL(root), bytes.NewReader(body))
	if err != nil {
		return false
	}
	for name, value := range customHeaders {
		req.Header.Set(name, value)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("x-api-key", key)
	req.Header.Set("Authorization", "Bearer "+key)
	modelhttp.SetDefaultUserAgent(req.Header)
	modelhttp.SetOpenCodeSession(req.Header, req.URL.String(), modelhttp.OpenCodeSessionHeaderValue(rawHeaders))
	resp, err := doer.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return StatusOK(resp.StatusCode)
}
