package hubttft

import (
	"bytes"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	coltrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	protobuf "google.golang.org/protobuf/proto"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/telemetry"
)

// A client operation's message is timed from its admission (Admitted, admission_started), any other operation not; the
// send handler goes on with it (Received, hub_received), or starts one for a plain send. Both lines carry the client's
// message id only as its SendTraceID.
func TestAdmittedAndReceived(t *testing.T) {
	var out bytes.Buffer
	logger := log.New(&out, "", 0)
	in := httptest.NewRequest(http.MethodPost, "/api/v1/client-ops", nil)
	if none, r := Admitted(in, logger, false, "client-1", time.Now()); none != nil || r != in {
		t.Fatal("an operation that is no message was timed")
	}
	op, r := Admitted(in, logger, true, "client-1", time.Now())
	send, _ := Received(r, logger, "client-1", time.Now())
	plain, _ := Received(httptest.NewRequest(http.MethodPost, "/x", nil), logger, "", time.Now())
	id := proto.SendTraceID("client-1")
	if send != op || plain == op || !strings.Contains(out.String(), "trace="+id+" phase=admission_started ") ||
		!strings.Contains(out.String(), "trace="+id+" phase=hub_received ") ||
		!strings.Contains(out.String(), "trace=none phase=hub_received ") {
		t.Errorf("logged %q", out.String())
	}
}

// Begin hands on the timing a request carries (a client operation's message, timed from its admission) and starts one
// otherwise; a nil Timing marks nothing; a mark is the same send_timing line as before; while traces are off no send
// has a trace for its node.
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
	if none.Trace() != "" || first.Trace() != "" {
		t.Error("a send has a trace while traces are off")
	}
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
	stop := collect(t, "always_on")
	send := NewTiming(nil, "none", time.Now())
	for _, phase := range []string{"hub_received", "dispatch_started", "node_returned"} {
		send.Mark(phase, true)
	}
	sent := bytes.Join(stop(), nil)
	if !bytes.Contains(sent, []byte("message.send")) || !bytes.Contains(sent, []byte("message.deliver")) {
		t.Errorf("no span of the send without a client message id reached the Collector")
	}
}

// A send a request from the user's own device brought joins the trace its page started (telemetry.Request), on a hub
// that samples none of its own: message.send under the request's span with the send's trace id, and message.execute
// under it from the dispatch to the first token.
func TestTimingJoinsTheRequestsTrace(t *testing.T) {
	stop := collect(t, "parentbased_traceidratio")
	const page, pageSpan, route = "4bf92f3577b34da6a3ce929d0e0e4736", "00f067aa0ba902b7", "POST /api/v1/sessions/{mid}/{sid}/messages"
	in := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/m1/s1/messages", nil)
	in.Header.Set("traceparent", "00-"+page+"-"+pageSpan+"-01")
	r, done := telemetry.Request(in, "device-1", route)
	_, r = Received(r, nil, "client-1", time.Now())
	var tr Tracker
	turn := tr.Dispatch(r.Context(), "m1", "s1")
	turn.Returned(true)
	tr.Delta("m1", "s1", "Hello", time.Now())
	done(http.StatusOK)

	spans := map[string]*tracepb.Span{}
	for _, body := range stop() {
		var req coltrace.ExportTraceServiceRequest
		if err := protobuf.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for _, rs := range req.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				for _, s := range ss.Spans {
					spans[s.Name] = s
				}
			}
		}
	}
	request, send, execute := spans[route], spans["message.send"], spans["message.execute"]
	if request == nil || send == nil || execute == nil {
		t.Fatalf("spans %v", spans)
	}
	for _, s := range spans {
		if hex.EncodeToString(s.TraceId) != page {
			t.Errorf("%s is in trace %x, not the page's", s.Name, s.TraceId)
		}
	}
	if hex.EncodeToString(request.ParentSpanId) != pageSpan || !bytes.Equal(send.ParentSpanId, request.SpanId) ||
		!bytes.Equal(execute.ParentSpanId, send.SpanId) {
		t.Error("the spans are not the page's request's, the request's and the send's children")
	}
	traceID := ""
	for _, kv := range send.Attributes {
		if kv.Key == "persona.send.trace" {
			traceID = kv.Value.GetStringValue()
		}
	}
	if traceID != proto.SendTraceID("client-1") {
		t.Errorf("message.send carries trace %q, want the send_timing lines' %q", traceID, proto.SendTraceID("client-1"))
	}
}

// collect runs telemetry sending traces to a fake Collector with sampler (and a ratio of 0 for the ratio samplers)
// until stop, which gives the trace exports it got.
func collect(t *testing.T, sampler string) (stop func() [][]byte) {
	t.Helper()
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
	t.Cleanup(collector.Close)
	run := telemetry.Start("persona-hub", "v1", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": collector.URL,
		"OTEL_TRACES_SAMPLER": sampler, "OTEL_TRACES_SAMPLER_ARG": "0"}, nil, t.Logf)
	if run == nil {
		t.Fatal("telemetry did not start")
	}
	return func() [][]byte {
		run.Stop()
		mu.Lock()
		defer mu.Unlock()
		return traces
	}
}
