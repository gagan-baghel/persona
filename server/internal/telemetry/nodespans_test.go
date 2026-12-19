package telemetry

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	coltrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	gproto "google.golang.org/protobuf/proto"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	nodeTrace  = "4bf92f3577b34da6a3ce929d0e0e4736"
	nodeParent = "00f067aa0ba902b7" // the hub's message.send
	nodeSpanID = "b7ad6b7169203331"
)

// pulled is a span as a node keeps it for its manager: message.node under the hub's send, started at start.
func pulled(start time.Time) proto.RelaySpan {
	return proto.RelaySpan{TraceID: nodeTrace, SpanID: nodeSpanID, ParentID: nodeParent, Name: "message.node",
		Kind: proto.RelaySpanServer, Start: start.UnixNano(), End: start.Add(420 * time.Millisecond).UnixNano(),
		Status: proto.RelayStatusOK, Ints: map[string]int64{"persona.node.t.input_written": 420},
		Strings: map[string]string{"persona.send.outcome": "ok"}}
}

// A pulled span keeps the rules or is dropped whole: lowercase hex ids that are not all zeros, a parent, the node's
// span name, a kind and a status from their sets, an end no earlier than its start, a start from fifteen minutes before
// to a minute after it is taken, a length of at most ten minutes.
func TestPulledSpanRules(t *testing.T) {
	now := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	res := resource.NewSchemaless()
	cases := []struct {
		name string
		edit func(*proto.RelaySpan)
		ok   bool
	}{
		{"as a node keeps it", func(*proto.RelaySpan) {}, true},
		{"an internal span that failed", func(s *proto.RelaySpan) { s.Kind, s.Status = proto.RelaySpanInternal, proto.RelayStatusError }, true},
		{"no status set", func(s *proto.RelaySpan) { s.Status = proto.RelayStatusUnset }, true},
		{"fourteen minutes old", func(s *proto.RelaySpan) {
			s.Start, s.End = now.Add(-14*time.Minute).UnixNano(), now.Add(-14*time.Minute).UnixNano()
		}, true},
		{"no parent", func(s *proto.RelaySpan) { s.ParentID = "" }, false},
		{"a parent of zeros", func(s *proto.RelaySpan) { s.ParentID = "0000000000000000" }, false},
		{"an uppercase trace id", func(s *proto.RelaySpan) { s.TraceID = proto.RelayTraceID(strings.ToUpper(nodeTrace)) }, false},
		{"a trace id of zeros", func(s *proto.RelaySpan) { s.TraceID = proto.RelayTraceID(strings.Repeat("0", 32)) }, false},
		{"a short span id", func(s *proto.RelaySpan) { s.SpanID = "b7ad6b71" }, false},
		{"the hub's span name", func(s *proto.RelaySpan) { s.Name = "message.send" }, false},
		{"a name of its own", func(s *proto.RelaySpan) { s.Name = "Send to Grace" }, false},
		{"another kind", func(s *proto.RelaySpan) { s.Kind = "page" }, false},
		{"no kind", func(s *proto.RelaySpan) { s.Kind = "" }, false},
		{"another status", func(s *proto.RelaySpan) { s.Status = "failed" }, false},
		{"no status", func(s *proto.RelaySpan) { s.Status = "" }, false},
		{"ends before it starts", func(s *proto.RelaySpan) { s.End = s.Start - 1 }, false},
		{"longer than ten minutes", func(s *proto.RelaySpan) { s.End = s.Start + int64(10*time.Minute) + 1 }, false},
		{"sixteen minutes old", func(s *proto.RelaySpan) {
			s.Start, s.End = now.Add(-16*time.Minute).UnixNano(), now.Add(-15*time.Minute).UnixNano()
		}, false},
		{"two minutes ahead", func(s *proto.RelaySpan) {
			s.Start, s.End = now.Add(2*time.Minute).UnixNano(), now.Add(3*time.Minute).UnixNano()
		}, false},
	}
	for _, c := range cases {
		s := pulled(now.Add(-2 * time.Second))
		c.edit(&s)
		ro, ok := pulledSpan(s).span(res, NodeMachine{}, now)
		if ok != c.ok {
			t.Errorf("%s: taken %v, want %v", c.name, ok, c.ok)
			continue
		}
		if ok && (ro.Parent().SpanID().String() != string(s.ParentID) || ro.SpanContext().TraceID().String() != string(s.TraceID)) {
			t.Errorf("%s: left as trace %s parent %s", c.name, ro.SpanContext().TraceID(), ro.Parent().SpanID())
		}
	}
}

// A pulled span carries only a node span's attributes with values that fit: each phase of a send from 0 to ten minutes
// in milliseconds, how it ended and the way it went in from their closed sets. A key of another kind of span, a boolean, a long or unlisted
// string, and a persona.node.machine of the node's own are left out; the manager's is added.
func TestPulledAttributes(t *testing.T) {
	s := pulledSpan{
		Ints: map[string]int64{"persona.node.t.typing_locked": 3, "persona.node.t.input_written": 600000,
			"persona.node.t.auth_checked": -1, "persona.node.t.preflight_done": 600001, "persona.web.requests": 2,
			"http.response.status_code": 200},
		Strings: map[string]string{"persona.send.outcome": "failed", "persona.node.machine": "0123456789abcdef",
			"persona.node.route": "terminal", "persona.web.page": "session.chat", "service.name": "persona-node"},
		Bools: map[string]bool{"persona.node.t.typing_locked": true},
	}
	machine := NodeMachineOf([]byte("a key only the manager has"), "machine-1")
	got := fmt.Sprint(attrMapOf(s.attributes(machine)))
	want := fmt.Sprintf("map[persona.node.machine:%s persona.node.route:terminal persona.node.t.input_written:600000 "+
		"persona.node.t.typing_locked:3 persona.send.outcome:failed]", machine.tag)
	if got != want {
		t.Errorf("attributes %s, want %s", got, want)
	}
	s.Strings["persona.send.outcome"] = "a message for Grace about the trip"
	s.Strings["persona.node.route"] = "grace-laptop"
	if got := attrMapOf(s.attributes(NodeMachine{})); got["persona.send.outcome"] != "" || got["persona.node.machine"] != "" ||
		got["persona.node.route"] != "" {
		t.Errorf("a text outcome or route, or an absent machine, left: %v", got)
	}
	s.Strings["persona.send.outcome"] = "ok" + strings.Repeat(" ", pulledText)
	if got := attrMapOf(s.attributes(NodeMachine{})); got["persona.send.outcome"] != "" {
		t.Errorf("a string over %d characters left: %v", pulledText, got)
	}
}

// What a node relays (relay.go's relaySpan) is what its manager takes: its send's span keeps its ids, times, kind,
// status, phases and outcome on the way through both.
func TestRelayedSpanIsTaken(t *testing.T) {
	now := time.Now()
	tid, _ := trace.TraceIDFromHex(nodeTrace)
	sid, _ := trace.SpanIDFromHex(nodeSpanID)
	pid, _ := trace.SpanIDFromHex(nodeParent)
	ro := tracetest.SpanStub{Name: "message.node", SpanKind: trace.SpanKindServer, StartTime: now.Add(-time.Second),
		EndTime:     now.Add(-time.Second + 420*time.Millisecond),
		SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}),
		Parent:      trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: pid, TraceFlags: trace.FlagsSampled, Remote: true}),
		Status:      sdktrace.Status{Code: codes.Error},
		Attributes: []attribute.KeyValue{attribute.Int64("persona.node.t.typing_locked", 3),
			attribute.Int64("persona.node.t.start_attempt_failed", 400), attribute.String("persona.send.outcome", "failed")},
	}.Snapshot()
	relayed, ok := relaySpan(ro)
	if !ok {
		t.Fatal("the node did not relay its send's span")
	}
	taken, ok := pulledSpan(relayed).span(resource.NewSchemaless(), NodeMachine{}, now)
	if !ok {
		t.Fatalf("the manager refused what the node relayed: %+v", relayed)
	}
	if taken.SpanContext().SpanID() != sid || taken.Parent().SpanID() != pid || taken.SpanKind() != trace.SpanKindServer ||
		taken.Status().Code != codes.Error || !taken.StartTime().Equal(ro.StartTime()) || !taken.EndTime().Equal(ro.EndTime()) {
		t.Errorf("taken as %v", taken)
	}
	if got := fmt.Sprint(attrMapOf(taken.Attributes())); got != "map[persona.node.t.start_attempt_failed:400 "+
		"persona.node.t.typing_locked:3 persona.send.outcome:failed]" {
		t.Errorf("attributes %s", got)
	}
}

// A computer's tag is 16 lowercase hex characters of an HMAC of its machine id: the same for the same key and machine,
// another for another machine or key, none without either, and never the id itself.
func TestNodeMachineOf(t *testing.T) {
	key := []byte("a key only the manager has")
	a := NodeMachineOf(key, "machine-1")
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(a.tag) || !instanceID.MatchString(a.tag) {
		t.Fatalf("tag %q", a.tag)
	}
	if NodeMachineOf(key, "machine-1") != a {
		t.Error("the same machine under the same key has two tags")
	}
	if NodeMachineOf(key, "machine-2") == a || NodeMachineOf([]byte("another key"), "machine-1") == a {
		t.Error("another machine or key has the same tag")
	}
	if NodeMachineOf(nil, "machine-1") != (NodeMachine{}) || NodeMachineOf(key, "") != (NodeMachine{}) {
		t.Error("a tag without a key or a machine")
	}
	if !NewEgress().String(keyNodeMachine.name, a.tag) {
		t.Error("the egress drops the tag")
	}
}

// Each node version gets its resource once; past pulledVersions a new one shares the resource without a version, and
// every one of them is known for the export to keep (export.go). A version that is a machine's name does not leave.
func TestNodeResources(t *testing.T) {
	var n nodeResources
	own := resource.NewSchemaless()
	first := n.of(own, "v1.2.3")
	if n.of(own, "v1.2.3") != first || !n.has(first) || n.has(own) {
		t.Fatal("a version's resource made twice, or the program's own taken for a node's")
	}
	if got := resourceText(first); got != "service.name=persona-node,service.version=v1.2.3" {
		t.Errorf("resource %s", got)
	}
	for i := range pulledVersions {
		n.of(own, fmt.Sprintf("v0.0.%d", i))
	}
	past := n.of(own, "v9.9.9")
	if got := resourceText(past); got != "service.name=persona-node" || !n.has(past) || n.of(own, "v9.9.8") != past {
		t.Errorf("a version past the cap: %s", got)
	}
	var m nodeResources
	if got := resourceText(m.of(own, "C:\\Users\\grace")); got != "service.name=persona-node" {
		t.Errorf("a version that is no token left: %s", got)
	}
}

// Pulled spans leave with the node's ids and times, its parent the hub's send, under persona-node and the node's
// version, with the computer's tag; the program's own spans keep the program's resource. Nothing is taken while traces
// are not sent.
func TestNodeSpansLeaveAsSent(t *testing.T) {
	quietEnv(t)
	start := time.Now().Add(-2 * time.Second)
	good, bad := pulled(start), pulled(start)
	bad.SpanID, bad.ParentID = "c7ad6b7169203331", ""
	machine := NodeMachineOf([]byte("a key only the manager has"), "machine-1")
	if NodeSpans([]proto.RelaySpan{good}, "v1.0.0", machine) != 0 {
		t.Fatal("node spans taken while telemetry is off")
	}
	rc, url := newReceiver(t)
	r := Start("persona-manager", "v2.0.0", map[string]string{envEndpoint: url}, nil, t.Logf)
	if r == nil {
		t.Fatal("did not start")
	}
	if got := NodeSpans([]proto.RelaySpan{good, bad}, "v1.0.0", machine); got != 1 {
		t.Errorf("took %d spans, want 1", got)
	}
	_, own := r.tracer.Start(t.Context(), "message.send")
	own.End()
	r.Stop()

	rc.mu.Lock()
	defer rc.mu.Unlock()
	var nodes []*tracepb.Span
	for _, body := range rc.bodies["/v1/traces"] {
		var req coltrace.ExportTraceServiceRequest
		if err := gproto.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		for _, rs := range req.ResourceSpans {
			res := attrMap(rs.Resource.Attributes)
			for _, ss := range rs.ScopeSpans {
				for _, s := range ss.Spans {
					if res["service.name"] != "persona-node" {
						if s.Name != "message.send" || res["service.name"] != "persona-manager" {
							t.Errorf("span %q under %v", s.Name, res)
						}
						continue
					}
					if fmt.Sprint(res) != "map[service.name:persona-node service.version:v1.0.0]" {
						t.Errorf("node resource %v", res)
					}
					nodes = append(nodes, s)
				}
			}
		}
	}
	if len(nodes) != 1 {
		t.Fatalf("%d node spans left, want 1", len(nodes))
	}
	s := nodes[0]
	if s.Name != "message.node" || fmt.Sprintf("%x", s.TraceId) != nodeTrace || fmt.Sprintf("%x", s.SpanId) != nodeSpanID ||
		fmt.Sprintf("%x", s.ParentSpanId) != nodeParent || s.Kind != tracepb.Span_SPAN_KIND_SERVER ||
		s.Status.GetCode() != tracepb.Status_STATUS_CODE_OK || s.StartTimeUnixNano != uint64(start.UnixNano()) ||
		s.EndTimeUnixNano-s.StartTimeUnixNano != uint64(420*time.Millisecond) {
		t.Errorf("message.node left as %v", s)
	}
	want := fmt.Sprintf("map[persona.node.machine:%s persona.node.t.input_written:420 persona.send.outcome:ok]", machine.tag)
	if got := fmt.Sprint(attrMap(s.Attributes)); got != want {
		t.Errorf("attributes %s, want %s", got, want)
	}
}

// attrMapOf is kvs by key, each value as text.
func attrMapOf(kvs []attribute.KeyValue) map[string]string {
	out := map[string]string{}
	for _, kv := range kvs {
		out[string(kv.Key)] = kv.Value.Emit()
	}
	return out
}

// resourceText is res's attributes as key=value, joined by commas in their order.
func resourceText(res *resource.Resource) string {
	var parts []string
	for _, kv := range res.Attributes() {
		parts = append(parts, string(kv.Key)+"="+kv.Value.Emit())
	}
	return strings.Join(parts, ",")
}
