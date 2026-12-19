package extmgr

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// The web app's spans: telemetry_rum is offered while traces are sent and the sampler keeps any; {"spans": []} is
// taken and answers the ratio; more than 30 spans in a request is refused; each device sends at most 600 a minute.
func TestWebSpans(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer collector.Close()
	for _, name := range []string{"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_SDK_DISABLED", "OTEL_TRACES_EXPORTER",
		"OTEL_METRICS_EXPORTER", "OTEL_RESOURCE_ATTRIBUTES", "OTEL_TRACES_SAMPLER", "OTEL_TRACES_SAMPLER_ARG"} {
		t.Setenv(name, "")
	}
	off := telemetry.Start("persona-manager", "v1", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": collector.URL,
		"OTEL_TRACES_SAMPLER": "always_off"}, nil, t.Logf)
	if containsStr(h.features(), telemetryRUMFeature) {
		t.Error("telemetry_rum while the sampler keeps no trace")
	}
	off.Stop()

	run := telemetry.Start("persona-manager", "v1", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": collector.URL,
		"OTEL_TRACES_SAMPLER_ARG": "0.25"}, nil, t.Logf)
	if run == nil {
		t.Fatal("telemetry did not start")
	}
	defer run.Stop()
	if !containsStr(h.features(), telemetryRUMFeature) {
		t.Fatalf("no telemetry_rum with traces on: %v", h.features())
	}
	if code, out := call(t, mux, "POST", "/api/v1/telemetry/web", h.cfg.Token, `{"spans": []}`); code != http.StatusAccepted ||
		out["enabled"] != true || out["trace_ratio"] != 0.25 || out["recorded"] != float64(0) || out["throttled"] != nil {
		t.Fatalf("an empty batch: %d %v", code, out)
	}
	many := `{"spans": [` + strings.TrimSuffix(strings.Repeat(`{"kind": "op"},`, webSpansMost+1), ",") + `]}`
	if code, _ := call(t, mux, "POST", "/api/v1/telemetry/web", h.cfg.Token, many); code != http.StatusBadRequest {
		t.Fatalf("%d spans in a request: %d", webSpansMost+1, code)
	}
	if code, _ := call(t, mux, "POST", "/api/v1/telemetry/web", deviceToken("watch", roleAnswer), `{"spans": []}`); code != http.StatusForbidden {
		t.Fatalf("an answer-only device: %d", code)
	}
	span := fmt.Sprintf(`{"trace_id": "4bf92f3577b34da6a3ce929d0e0e4736", "span_id": "00f067aa0ba902b7", "kind": "op",
		"name": "chat.send", "start": %d, "duration": 812, "attrs": {"page": "session.chat"}}`, time.Now().UnixMilli())
	if code, out := call(t, mux, "POST", "/api/v1/telemetry/web", h.cfg.Token, `{"spans": [`+span+`, {"kind": "op"}]}`); code != http.StatusAccepted ||
		out["recorded"] != float64(1) {
		t.Fatalf("one good span of two: %d %v", code, out)
	}

	var b webSpanBudget
	minute := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	if got := b.take("a", 590, minute); got != 590 {
		t.Errorf("took %d of 590", got)
	}
	if got := b.take("a", 30, minute.Add(30*time.Second)); got != 10 {
		t.Errorf("took %d of 30 with 10 left", got)
	}
	if got := b.take("b", 30, minute.Add(59*time.Second)); got != 30 {
		t.Errorf("another device took %d of 30", got)
	}
	if got := b.take("a", 5, minute.Add(59*time.Second)); got != 0 {
		t.Errorf("took %d past the minute's most", got)
	}
	if got := b.take("a", 30, minute.Add(time.Minute)); got != 30 {
		t.Errorf("the next minute took %d of 30", got)
	}
}
