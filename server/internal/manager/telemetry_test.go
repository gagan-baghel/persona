package manager

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/idleness"
	"github.com/nwverse/persona/server/internal/telemetry"
)

// A manager made in the app (`manager run`) sends as the hub's own manager does once a Collector is named: its
// extensions' calls among what it sends, as persona-manager.
func TestManagerRunStartsTelemetry(t *testing.T) {
	dir, _, _ := boundBinaryEnv(t)
	var mu sync.Mutex
	var metrics [][]byte
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/v1/metrics" {
			mu.Lock()
			metrics = append(metrics, body)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()
	for _, name := range []string{"OTEL_SDK_DISABLED", "OTEL_RESOURCE_ATTRIBUTES", "OTEL_SERVICE_NAME", "OTEL_EXPORTER_OTLP_PROTOCOL",
		"OTEL_METRICS_EXPORTER", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "OTEL_EXPORTER_OTLP_HEADERS"} {
		t.Setenv(name, "")
	}
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	done := make(chan struct{})
	out, runs, err := runBoundInTest(t, dir, nil, func(context.Context) idleness.Report { return idleOf(true, "") }, nil,
		func(int) {
			telemetry.ExtensionCall("sentry", "ping", time.Millisecond, false)
			close(done)
		}, done)
	if (err != nil && !errors.Is(err, context.Canceled)) || runs != 1 {
		t.Fatalf("err=%v runs=%d\n%s", err, runs, out)
	}
	mu.Lock()
	defer mu.Unlock()
	sent := bytes.Join(metrics, nil)
	if !bytes.Contains(sent, []byte("persona-manager")) || !bytes.Contains(sent, []byte("persona.extension.calls")) {
		t.Errorf("the manager sent no extension calls as persona-manager (%d metric exports)", len(metrics))
	}
}
