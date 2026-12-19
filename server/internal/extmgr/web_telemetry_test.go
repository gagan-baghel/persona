package extmgr

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/telemetry"
)

// The web app's timings: only the user's own full devices may send them; while telemetry is off nothing is recorded
// and the feature is not offered; while it is on, the feature is offered and only measures telemetry takes are
// recorded.
func TestWebTelemetry(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	body := `{"measures": [{"name": "lcp", "value": 1840}, {"name": "inp", "value": 120}, {"name": "cls", "value": 35},
		{"name": "user_typing", "value": 5}, {"name": "load", "value": -1}, {"name": "ttfb", "value": 99999999}]}`

	if code, _ := call(t, mux, "POST", "/api/v1/telemetry/web", deviceToken("watch", roleAnswer), body); code != http.StatusForbidden {
		t.Fatalf("an answer-only device: %d", code)
	}
	if code, out := call(t, mux, "POST", "/api/v1/telemetry/web", h.cfg.Token, body); code != 200 || out["enabled"] != false {
		t.Fatalf("telemetry off: %d %v", code, out)
	}
	if containsStr(h.features(), telemetryFeature) {
		t.Fatal("the feature without telemetry")
	}

	collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer collector.Close()
	for _, name := range []string{"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_SDK_DISABLED", "OTEL_METRICS_EXPORTER", "OTEL_RESOURCE_ATTRIBUTES"} {
		t.Setenv(name, "")
	}
	run := telemetry.Start("persona-manager", "v1", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": collector.URL}, nil, t.Logf)
	if run == nil {
		t.Fatal("telemetry did not start")
	}
	defer run.Stop()
	if !containsStr(h.features(), telemetryFeature) {
		t.Fatalf("no feature with telemetry on: %v", h.features())
	}
	if code, out := call(t, mux, "POST", "/api/v1/telemetry/web", h.cfg.Token, body); code != http.StatusAccepted ||
		out["enabled"] != true || out["recorded"] != float64(3) {
		t.Fatalf("telemetry on: %d %v", code, out)
	}
	if code, _ := call(t, mux, "POST", "/api/v1/telemetry/web", h.cfg.Token, `{"measures": "lcp"}`); code != http.StatusBadRequest {
		t.Fatalf("a malformed body: %d", code)
	}
}
