package hubttft

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/telemetry"
)

// Begin hands on the timing a request carries (a client operation's message, timed from its admission) and starts one
// otherwise; a nil Timing marks nothing; a mark is the same send_timing line as before.
func TestTimingBeginAndMark(t *testing.T) {
	var out bytes.Buffer
	logger := log.New(&out, "", 0)
	start := time.Now().Add(-time.Second)
	first, r := Begin(httptest.NewRequest(http.MethodPost, "/x", nil), logger, "a1b2", start)
	again, r2 := Begin(r, logger, "c3d4", time.Now())
	if again != first || r2 != r || TimingOf(r.Context()) != first {
		t.Fatal("a request's timing was not handed on")
	}
	var none *Timing
	none.Mark("hub_received", true)
	first.Mark("hub_received", true)
	if line := out.String(); !strings.HasPrefix(line, "send_timing trace=a1b2 phase=hub_received elapsed_ms=") ||
		!strings.HasSuffix(line, " ok=true\n") {
		t.Errorf("logged %q", line)
	}
}

// A client operation's message is timed from its admission (Start), and delivery recovery compares the transcript with
// when the send handler took it (Sent), however slow the admission was; a send that was no client operation's has the
// one time for both, the send handler's start.
func TestTimingStartAndSent(t *testing.T) {
	admitted := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	sendStart := admitted.Add(5 * time.Second)                                                             // a slow admission
	op, r := Begin(httptest.NewRequest(http.MethodPost, "/api/v1/client-ops", nil), nil, "a1b2", admitted) // clientops.go
	send, _ := Begin(r, nil, "a1b2", sendStart)                                                            // send.go
	if send != op || !send.Start().Equal(admitted) || !send.Sent().Equal(sendStart) {
		t.Errorf("a slow admission: start %v, sent %v; want %v, %v", send.Start(), send.Sent(), admitted, sendStart)
	}
	plainStart := admitted.Add(time.Minute)
	plain, _ := Begin(httptest.NewRequest(http.MethodPost, "/api/v1/sessions/s/send", nil), nil, "none", plainStart)
	if !plain.Start().Equal(plainStart) || !plain.Sent().Equal(plainStart) {
		t.Errorf("a plain send: start %v, sent %v; want both %v", plain.Start(), plain.Sent(), plainStart)
	}
}

// Every send reaches telemetry as a span, one with no client message id (trace "none" in its log line) too.
func TestTimingTracesEverySend(t *testing.T) {
	for _, name := range []string{"OTEL_SDK_DISABLED", "OTEL_RESOURCE_ATTRIBUTES", "OTEL_SERVICE_NAME", "OTEL_EXPORTER_OTLP_PROTOCOL",
		"OTEL_TRACES_EXPORTER", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_HEADERS", "OTEL_TRACES_SAMPLER_ARG"} {
		t.Setenv(name, "")
	}
	var mu sync.Mutex
	var traces [][]byte
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/v1/traces" {
			mu.Lock()
			traces = append(traces, body)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()
	run := telemetry.Start("persona-hub", "v1", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": collector.URL,
		"OTEL_TRACES_SAMPLER": "always_on"}, nil, t.Logf)
	if run == nil {
		t.Fatal("telemetry did not start")
	}
	send := NewTiming(nil, "none", time.Now())
	for _, phase := range []string{"hub_received", "dispatch_started", "node_returned"} {
		send.Mark(phase, true)
	}
	run.Stop()
	mu.Lock()
	defer mu.Unlock()
	sent := bytes.Join(traces, nil)
	if !bytes.Contains(sent, []byte("message.send")) || !bytes.Contains(sent, []byte("message.deliver")) {
		t.Errorf("no span of the send without a client message id reached the Collector (%d exports)", len(traces))
	}
}
