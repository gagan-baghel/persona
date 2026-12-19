package telemetry

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// The hub's send phases (SendPhase, keyed by the hub's own value for each send) become a span per send that went ahead
// with a child span per phase, and the feedback and execution latencies two histograms: feedback from every send that
// told the apps Processing, execution from every send the Agent got (a failed one is not counted). A send with no
// client message id is traced too; a duplicate that never went ahead leaves no span.
func TestSendsBecomeSpansAndLatencies(t *testing.T) {
	quietEnv(t)
	rc, url := newReceiver(t)
	r := Start("persona-hub", "v1", map[string]string{envEndpoint: url, envSampler: "always_on"}, nil, t.Logf)
	if r == nil {
		t.Fatal("did not start")
	}
	clientOp, failing, noClientID, duplicate := new(int), new(int), new(int), new(int)
	for _, m := range []struct {
		key   *int
		phase string
		ms    int
		ok    bool
	}{
		// a client operation's message: admitted before the send itself
		{clientOp, "admission_started", 0, true}, {clientOp, "admission_done", 16, true},
		{clientOp, phaseReceived, 17, true}, {clientOp, phaseProcessing, 20, true},
		{clientOp, "params_started", 21, true}, {clientOp, "params_done", 40, true},
		{clientOp, phaseDispatched, 41, true}, {clientOp, phaseDelivered, 120, true},
		{failing, phaseReceived, 0, true}, {failing, phaseProcessing, 2, true}, {failing, phaseDispatched, 5, true},
		{failing, phaseDelivered, 30, false},
		// no client message id: never told Processing, straight to the node
		{noClientID, phaseReceived, 0, true}, {noClientID, phaseDispatched, 3, true}, {noClientID, phaseDelivered, 50, true},
		{duplicate, phaseReceived, 0, true},
	} {
		SendPhase(m.key, SendOrigin{}, m.phase, time.Duration(m.ms)*time.Millisecond, m.ok)
	}
	r.Stop()

	rc.mu.Lock()
	defer rc.mu.Unlock()
	spans := map[string][]*tracepb.Span{}
	for _, body := range rc.bodies["/v1/traces"] {
		var req coltrace.ExportTraceServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for _, rs := range req.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				for _, s := range ss.Spans {
					spans[s.Name] = append(spans[s.Name], s)
				}
			}
		}
	}
	count := map[string]int{}
	for name, ss := range spans {
		count[name] = len(ss)
	}
	want := map[string]int{spanSend: 3, spanProcessing: 2, spanAdmission: 1, spanPrepare: 1, spanDeliver: 3}
	if fmt.Sprint(count) != fmt.Sprint(want) {
		t.Errorf("spans %v, want %v", count, want)
	}
	for _, s := range spans[spanDeliver] {
		ms := (s.EndTimeUnixNano - s.StartTimeUnixNano) / uint64(time.Millisecond)
		if ms != 79 && ms != 25 && ms != 47 {
			t.Errorf("message.deliver lasted %d ms, want 79, 25 or 47", ms)
		}
	}
	failed := 0
	for _, s := range spans[spanSend] {
		if s.Status.GetCode() == tracepb.Status_STATUS_CODE_ERROR {
			failed++
		}
		if len(s.Attributes) != 1 || s.Attributes[0].Key != keySendOutcome.name {
			t.Errorf("message.send attributes %v", s.Attributes)
		}
	}
	if failed != 1 {
		t.Errorf("%d failed sends, want 1", failed)
	}

	counts, sums := map[string]uint64{}, map[string]float64{}
	for _, body := range rc.bodies["/v1/metrics"] {
		var req colmetrics.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					for _, p := range m.GetHistogram().GetDataPoints() {
						counts[m.Name] += p.Count
						sums[m.Name] += p.GetSum()
					}
				}
			}
		}
	}
	if counts[metricFeedback.name] != 2 || sums[metricFeedback.name] != 22 {
		t.Errorf("feedback: %d sends, %v ms; want 2, 22", counts[metricFeedback.name], sums[metricFeedback.name])
	}
	if counts[metricExecution.name] != 2 || sums[metricExecution.name] != 170 {
		t.Errorf("execution: %d sends, %v ms; want 2, 170", counts[metricExecution.name], sums[metricExecution.name])
	}
}

// A send that went ahead and never finishes ends as unfinished after sendsLongest, at its last mark; one that never went
// ahead is let go then with no span; past sendsMost sends in flight a new one is not followed, unless one of them only
// waits for its first token, which is let go for it; a first token never starts following a send; each key is its own
// send.
func TestSendsAreBounded(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp)).Tracer("t")
	var s sends
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	old, joined := new(int), new(int)
	s.mark(tracer, old, SendOrigin{}, phaseReceived, t0, 0, true)
	s.mark(tracer, old, SendOrigin{}, phaseDispatched, t0.Add(time.Second), time.Second, true)
	s.mark(tracer, joined, SendOrigin{}, phaseReceived, t0, 0, true)
	s.mark(tracer, new(int), SendOrigin{}, phaseReceived, t0.Add(sendsLongest), 0, true)
	ended := exp.GetSpans()
	if len(ended) != 1 || ended[0].Name != spanSend || !ended[0].EndTime.Equal(t0.Add(time.Second)) ||
		!slices.ContainsFunc(ended[0].Attributes, func(kv attribute.KeyValue) bool { return kv.Value.AsString() == "unfinished" }) {
		t.Fatalf("swept %v", ended)
	}
	if s.flights[old] != nil || s.flights[joined] != nil {
		t.Error("a swept send is still followed")
	}
	for range sendsMost + 5 {
		s.mark(tracer, new(int), SendOrigin{}, phaseReceived, t0.Add(sendsLongest), 0, true)
	}
	if n := len(s.flights); n != sendsMost {
		t.Errorf("%d sends followed, want %d", n, sendsMost)
	}

	var waiting sends
	later := t0.Add(2 * sendsLongest)
	waiting.mark(tracer, new(int), SendOrigin{}, phaseFirstToken, later, time.Second, true)
	for range sendsMost {
		key := new(int)
		waiting.mark(tracer, key, SendOrigin{}, phaseDispatched, later, 0, true)
		waiting.mark(tracer, key, SendOrigin{}, phaseDelivered, later, 0, true)
	}
	fresh := new(int)
	waiting.mark(tracer, fresh, SendOrigin{}, phaseReceived, later, 0, true)
	if n := len(waiting.flights); n != sendsMost || waiting.flights[fresh] == nil {
		t.Errorf("%d sends followed, the new one %v; want %d with it", n, waiting.flights[fresh], sendsMost)
	}
}
