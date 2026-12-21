package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	wire "github.com/nwverse/persona/server/internal/proto"
)

const (
	relayParentTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
	relayParentSpan  = "00f067aa0ba902b7"
	relayParent      = "00-" + relayParentTrace + "-" + relayParentSpan + "-01"
)

// freshRelay gives the test a node relay of its own on a clock it moves.
func freshRelay(t *testing.T) (*relay, func(time.Duration)) {
	t.Helper()
	now := time.Unix(1_766_000_000, 0)
	r := &relay{now: func() time.Time { return now }}
	old := nodeRelay
	nodeRelay = r
	t.Cleanup(func() { nodeRelay = old })
	return r, func(d time.Duration) { now = now.Add(d) }
}

func take(t *testing.T) wire.RelaySpans {
	t.Helper()
	got, err := TakeRelayed(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A node with no Collector of its own creates no span of a send until its manager asks; then the send's span waits
// for the next call, under the hub's trace and parent, its phases as integer attributes, through the egress.
func TestNodeRelaysItsSpansThroughItsManager(t *testing.T) {
	quietEnv(t)
	freshRelay(t)
	r := StartNode("v1", nil, t.Logf)
	if r == nil || !r.relayOnly {
		t.Fatalf("StartNode with no Collector = %+v, want a relay-only run", r)
	}
	defer r.Stop()
	t0 := time.Now()
	if s := startNodeSend(relayParent, t0); s != nil {
		t.Fatal("a span was started while no manager asks for them")
	}
	if got := take(t); len(got.Spans) != 0 || got.Dropped != 0 {
		t.Fatalf("first call = %+v, want nothing", got)
	}
	s := startNodeSend(relayParent, t0)
	if s == nil {
		t.Fatal("no span once the manager asks")
	}
	s.phase("typing_locked", 3*time.Millisecond, true)
	s.phase(phaseInputWritten, 9*time.Millisecond, true)
	if startNodeSend("", t0) != nil {
		t.Error("a send with no parent started a span: a node starts no trace of its own")
	}
	if err := r.spans.ForceFlush(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := take(t)
	if len(got.Spans) != 1 {
		t.Fatalf("relayed %d spans, want 1: %+v", len(got.Spans), got)
	}
	sp := got.Spans[0]
	if sp.TraceID != relayParentTrace || sp.ParentID != relayParentSpan || !sp.SpanID.Valid() || sp.Name != "message.node" ||
		sp.Kind != wire.RelaySpanServer || sp.Status != wire.RelayStatusUnset || sp.End-sp.Start != (9*time.Millisecond).Nanoseconds() {
		t.Errorf("relayed span = %+v", sp)
	}
	// how the send ended is an attribute of the span (outcome in sends.go), its status left unset
	if sp.Ints["persona.node.t.typing_locked"] != 3 || sp.Ints["persona.node.t.input_written"] != 9 || sp.Strings["persona.send.outcome"] != "ok" {
		t.Errorf("attributes = %v %v", sp.Ints, sp.Strings)
	}
	if got := take(t); len(got.Spans) != 0 {
		t.Errorf("a span was handed over twice: %+v", got)
	}
}

// A node with a Collector of its own sends there while its manager does not ask, and only to its manager while it
// does: never both.
func TestNodeRelayNeverSendsASpanTwice(t *testing.T) {
	quietEnv(t)
	freshRelay(t)
	rc, url := newReceiver(t)
	r := StartNode("v1", map[string]string{envEndpoint: url}, t.Logf)
	if r == nil || r.relayOnly {
		t.Fatalf("StartNode with a Collector = %+v, want a run that sends to it", r)
	}
	defer r.Stop()
	end := func() {
		s := startNodeSend(relayParent, time.Now())
		if s == nil {
			t.Fatal("no span")
		}
		s.phase(phaseInputWritten, time.Millisecond, true)
		if err := r.spans.ForceFlush(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	collected := func() int {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		return len(rc.bodies["/v1/traces"])
	}
	end()
	if collected() != 1 || len(take(t).Spans) != 0 {
		t.Fatalf("unarmed: collector got %d requests, want 1, and the relay nothing", collected())
	}
	end()
	if collected() != 1 || len(take(t).Spans) != 1 {
		t.Fatalf("armed: collector got %d requests, want still 1, and the relay the span", collected())
	}
}

// The queue: nothing while unarmed, at most relayPerMinute taken a minute and relayQueueMost waiting, at most
// RelaySpansMost spans and RelaySpansBytes of JSON an answer, what was dropped counted once; a minute with no call
// disarms it and lets go of what waits.
func TestNodeRelayBounds(t *testing.T) {
	r, advance := freshRelay(t)
	span := func(i int) wire.RelaySpan {
		return wire.RelaySpan{TraceID: relayParentTrace, SpanID: wire.RelaySpanID(fmt.Sprintf("%016x", i+1)), ParentID: relayParentSpan,
			Name: "message.node", Kind: wire.RelaySpanServer, Status: wire.RelayStatusOK}
	}
	batch := func(n, from int) []wire.RelaySpan {
		out := make([]wire.RelaySpan, n)
		for i := range out {
			out[i] = span(from + i)
		}
		return out
	}
	if r.add(batch(3, 0)) || r.armed() {
		t.Fatal("an unarmed relay took spans")
	}
	take(t)
	if !r.add(batch(400, 0)) || len(r.queue) != relayPerMinute || r.dropped != 400-relayPerMinute {
		t.Fatalf("queued %d, dropped %d", len(r.queue), r.dropped)
	}
	first := take(t)
	if len(first.Spans) != wire.RelaySpansMost || first.Dropped != 400-relayPerMinute || first.Spans[0].SpanID != span(0).SpanID {
		t.Fatalf("first answer: %d spans, dropped %d", len(first.Spans), first.Dropped)
	}
	advance(59 * time.Second)
	take(t) // keeps it armed for another minute
	advance(2 * time.Second)
	waiting := len(r.queue)
	if !r.add(batch(relayPerMinute, 400)) || len(r.queue) != waiting+relayPerMinute || r.dropped != 0 {
		t.Fatalf("a new minute: queue %d (was %d), dropped %d", len(r.queue), waiting, r.dropped)
	}
	r.queue, r.queued = batch(relayQueueMost-10, 2000), nil
	if !r.add(batch(20, 3000)) || len(r.queue) != relayQueueMost || r.dropped != 10 {
		t.Fatalf("a full queue: %d waiting, dropped %d", len(r.queue), r.dropped)
	}
	// Big spans: an answer stops short of the byte bound.
	r.queue = nil
	big := batch(wire.RelaySpansMost, 1000)
	for i := range big {
		big[i].Strings = map[string]string{}
		for k := 0; k < 12; k++ {
			big[i].Strings[fmt.Sprintf("persona.k%02d", k)] = strings.Repeat("x", 60)
		}
	}
	r.queue = append(r.queue, big...)
	answer := take(t)
	b, _ := json.Marshal(answer)
	if len(answer.Spans) == 0 || len(answer.Spans) == wire.RelaySpansMost || len(b) > wire.RelaySpansBytes {
		t.Fatalf("an answer of %d spans is %d bytes", len(answer.Spans), len(b))
	}
	if len(r.queue) != wire.RelaySpansMost-len(answer.Spans) {
		t.Errorf("%d left for the next call", len(r.queue))
	}
	advance(relayArmed)
	if r.armed() || len(r.queue) != 0 || r.add(batch(1, 0)) {
		t.Error("a minute with no call did not disarm the relay and let go of its queue")
	}
}

// What leaves: a listed span with its parent, kind, status, times and attributes by type, a string longer than
// relayStringMost left behind; no unlisted span and no span without a parent.
func TestRelaySpanShape(t *testing.T) {
	tid, _ := trace.TraceIDFromHex(relayParentTrace)
	parent, _ := trace.SpanIDFromHex(relayParentSpan)
	own, _ := trace.SpanIDFromHex("1111111111111111")
	start := time.Unix(1_766_000_000, 5)
	stub := func(name string, withParent bool) sdktrace.ReadOnlySpan {
		s := tracetest.SpanStub{
			Name:        name,
			SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: own, TraceFlags: trace.FlagsSampled}),
			SpanKind:    trace.SpanKindServer,
			StartTime:   start,
			EndTime:     start.Add(time.Millisecond),
			Status:      sdktrace.Status{Code: codes.Error},
			Attributes: []attribute.KeyValue{attribute.Int64("persona.node.t.typing_locked", 4), attribute.Bool("persona.ok", true),
				attribute.String("persona.short", "word"), attribute.String("persona.long", strings.Repeat("y", relayStringMost+1)),
				attribute.Float64("persona.ratio", 0.5)},
		}
		if withParent {
			s.Parent = trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: parent, TraceFlags: trace.FlagsSampled, Remote: true})
		}
		return s.Snapshot()
	}
	got, ok := relaySpan(stub("message.node", true))
	want := wire.RelaySpan{TraceID: relayParentTrace, SpanID: "1111111111111111", ParentID: relayParentSpan, Name: "message.node",
		Kind: wire.RelaySpanServer, Start: start.UnixNano(), End: start.Add(time.Millisecond).UnixNano(), Status: wire.RelayStatusError,
		Ints: map[string]int64{"persona.node.t.typing_locked": 4}, Strings: map[string]string{"persona.short": "word"},
		Bools: map[string]bool{"persona.ok": true}}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if !ok || string(gotJSON) != string(wantJSON) {
		t.Errorf("relaySpan =\n%s, want\n%s", gotJSON, wantJSON)
	}
	if _, ok := relaySpan(stub(Unlisted, true)); ok {
		t.Error("an unlisted span would leave")
	}
	if _, ok := relaySpan(stub("message.node", false)); ok {
		t.Error("a span with no parent would leave")
	}
}
