package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFailedRequestLogsQueryShape(t *testing.T) {
	const (
		itemsPath = "/api/v1/sessions/m1/s1/items"
		query     = "?turns=2&q=13800138000&id=42&token=123456"
	)
	for _, tc := range []struct {
		name   string
		target string
		logged string
	}{
		{"items", itemsPath + query, itemsPath + "?id=…&q=…&token=…&turns=2"},
		{"no query", itemsPath, itemsPath},
		{"web share", "/share/synthetic-capability" + query, "/share/<capability>"},
		{"public share", publicSharePrefix + "synthetic-capability" + query, publicSharePrefix + "<capability>"},
		{"literal mask", "/share/%3Ccapability%3E" + query, "/share/<capability>"},
		{"install script", "/i/synthetic-code" + query, "/i/<code>"},
		{"docker script", "/i/synthetic-code/docker" + query, "/i/<code>/docker"},
		{"install prefix", "/i/" + query, "/i/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Hub{}
			logs := capturedLog(h)
			r := httptest.NewRequest(http.MethodGet, tc.target, nil)
			r.Header.Set("X-Client-Request-Id", "dead-22906")
			logRequests(h, http.NotFoundHandler()).ServeHTTP(httptest.NewRecorder(), r)
			line := logs.String()
			if !strings.HasPrefix(line, "[dead-22906] GET "+tc.logged+" -> 404 (") {
				t.Errorf("request log = %q, want path %q on the 404 line", line, tc.logged)
			}
			for _, hidden := range []string{"13800138000", "id=42", "123456", "synthetic-capability", "synthetic-code"} {
				if strings.Contains(line, hidden) {
					t.Errorf("request log leaked %q: %q", hidden, line)
				}
			}
		})
	}
}
