package telemetry

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/nwverse/persona/server/internal/proto"
)

// A node's spans through its manager (docs/protocol/protocol.md "Spans a node relays"). A node seldom has an OTLP
// Collector of its own, or a way to the operator's, so its manager asks it for its spans (proto.MethodTelemetrySpans,
// TakeRelayed) and exports them itself. A call arms the relay for relayArmed: while armed, the spans the node ends,
// already through its egress (spanExporter), wait in a queue for the next call, and none goes to the node's own
// Collector as well; unarmed, they go to that Collector as before, if there is one. A node with neither creates no span
// of a send (startNodeSend). Nothing is kept on disk, sent again or kept past relayArmed without a call.

// nodeProgram is a node's service.name.
const nodeProgram = "persona-node"

const (
	// relayArmed is how long a call keeps the relay armed: a manager asks every 10 seconds while it exports traces.
	relayArmed = time.Minute
	// relayQueueMost spans wait at most; relayPerMinute are taken into the queue in a minute at most. More are
	// dropped and counted (proto.RelaySpans.Dropped).
	relayQueueMost = 512
	relayPerMinute = 300
	// relayStringMost is the longest string attribute a relayed span carries; a longer one stays behind.
	relayStringMost = 64
)

// relay is the node's queue of spans for its manager.
type relay struct {
	mu      sync.Mutex
	now     func() time.Time
	until   time.Time // armed until then
	queue   []proto.RelaySpan
	dropped int
	queued  []time.Time // when the spans queued in the last minute were
}

// nodeRelay is the node's: one per process, as its spans are.
var nodeRelay = &relay{now: time.Now}

// armed says whether a call came within relayArmed. Past it, what waits is let go.
func (r *relay) armed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.armedLocked()
}

func (r *relay) armedLocked() bool {
	if r.now().Before(r.until) {
		return true
	}
	r.queue, r.queued = nil, nil
	return false
}

// add queues spans while armed, within relayQueueMost and relayPerMinute; false when unarmed (nothing queued).
func (r *relay) add(spans []proto.RelaySpan) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.armedLocked() {
		return false
	}
	now := r.now()
	cut := 0
	for cut < len(r.queued) && now.Sub(r.queued[cut]) >= time.Minute {
		cut++
	}
	r.queued = r.queued[cut:]
	for _, s := range spans {
		if len(r.queue) >= relayQueueMost || len(r.queued) >= relayPerMinute {
			r.dropped++
			continue
		}
		r.queue = append(r.queue, s)
		r.queued = append(r.queued, now)
	}
	return true
}

// take arms the relay for relayArmed and hands over what waits, from the oldest: at most proto.RelaySpansMost spans
// in at most proto.RelaySpansBytes of JSON, with the count dropped since the last take. A span too big on its own is
// dropped too.
func (r *relay) take() proto.RelaySpans {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.until = r.now().Add(relayArmed)
	out := proto.RelaySpans{Spans: []proto.RelaySpan{}}
	size := len(`{"spans":[],"dropped":9999999999}`)
	for len(r.queue) > 0 && len(out.Spans) < proto.RelaySpansMost {
		b, err := json.Marshal(r.queue[0])
		if err != nil || size+len(b)+1 > proto.RelaySpansBytes {
			if err == nil && len(out.Spans) > 0 {
				break // the next answer takes it
			}
			r.queue = r.queue[1:]
			r.dropped++
			continue
		}
		size += len(b) + 1
		out.Spans = append(out.Spans, r.queue[0])
		r.queue = r.queue[1:]
	}
	out.Dropped, r.dropped = r.dropped, 0
	return out
}

// TakeRelayed answers the manager's proto.MethodTelemetrySpans: the spans the node kept for it, and it keeps keeping
// them for another relayArmed. A node binds it (nodecmd); its parameters are ignored.
func TakeRelayed(context.Context, json.RawMessage) (proto.RelaySpans, error) {
	return nodeRelay.take(), nil
}

// relayExporter is the node's span exporter, under the egress (spanExporter): into the relay while it is armed,
// otherwise to the node's own Collector (next, nil without one).
type relayExporter struct {
	next  sdktrace.SpanExporter
	relay *relay
}

func (x relayExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	if x.relay.armed() {
		out := make([]proto.RelaySpan, 0, len(spans))
		for _, s := range spans {
			if rs, ok := relaySpan(s); ok {
				out = append(out, rs)
			}
		}
		if x.relay.add(out) {
			return nil
		}
	}
	if x.next == nil {
		return nil
	}
	return x.next.ExportSpans(ctx, spans)
}

func (x relayExporter) Shutdown(ctx context.Context) error {
	if x.next == nil {
		return nil
	}
	return x.next.Shutdown(ctx)
}

var relayKinds = map[trace.SpanKind]proto.RelaySpanKind{
	trace.SpanKindInternal: proto.RelaySpanInternal, trace.SpanKindServer: proto.RelaySpanServer,
	trace.SpanKindClient: proto.RelaySpanClient, trace.SpanKindProducer: proto.RelaySpanProducer,
	trace.SpanKindConsumer: proto.RelaySpanConsumer,
}

// relaySpan is s as the manager takes it; false for a span the egress named Unlisted and one with no parent (a node
// starts no trace of its own, so such a span is no send's).
func relaySpan(s sdktrace.ReadOnlySpan) (proto.RelaySpan, bool) {
	parent := s.Parent()
	if s.Name() == Unlisted || !parent.IsValid() || !s.SpanContext().IsValid() {
		return proto.RelaySpan{}, false
	}
	kind, ok := relayKinds[s.SpanKind()]
	if !ok {
		kind = proto.RelaySpanInternal
	}
	status := proto.RelayStatusUnset
	switch s.Status().Code {
	case codes.Ok:
		status = proto.RelayStatusOK
	case codes.Error:
		status = proto.RelayStatusError
	}
	out := proto.RelaySpan{
		TraceID:  proto.RelayTraceID(s.SpanContext().TraceID().String()),
		SpanID:   proto.RelaySpanID(s.SpanContext().SpanID().String()),
		ParentID: proto.RelaySpanID(parent.SpanID().String()),
		Name:     s.Name(),
		Kind:     kind,
		Start:    s.StartTime().UnixNano(),
		End:      s.EndTime().UnixNano(),
		Status:   status,
	}
	for _, kv := range s.Attributes() {
		key := string(kv.Key)
		switch kv.Value.Type() {
		case attribute.INT64:
			if out.Ints == nil {
				out.Ints = map[string]int64{}
			}
			out.Ints[key] = kv.Value.AsInt64()
		case attribute.BOOL:
			if out.Bools == nil {
				out.Bools = map[string]bool{}
			}
			out.Bools[key] = kv.Value.AsBool()
		case attribute.STRING:
			if v := kv.Value.AsString(); len(v) <= relayStringMost {
				if out.Strings == nil {
					out.Strings = map[string]string{}
				}
				out.Strings[key] = v
			}
		}
	}
	return out, true
}
