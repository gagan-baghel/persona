package telemetry

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// A message the hub sends to an Agent, as its send timing tells it (SendPhase, called by the hub's hubttft.Timing): each
// phase with the time since the hub received the message. Two histograms come from them, kept apart as Persona's design
// asks (docs/design/PRINCIPLES.md 7): feedback, receipt to the apps being told Processing, and execution, receipt to the
// Agent having the message. Each send that goes ahead (told Processing, or handed to a node) also becomes a span with a
// child span per phase; one that never does (a duplicate joining the first) leaves none. Its span joins the trace of
// the request that brought it when the hub continued its caller's (Request, SendFrom), and starts a trace of its own
// otherwise.
const (
	phaseReceived   = "hub_received"
	phaseProcessing = "processing_sent"
	phaseDispatched = "dispatch_started"
	phaseDelivered  = "node_returned"
	// phaseFirstToken is the Agent's first streamed token, which the hub's TTFT tracker sees (hubttft.Tracker): it ends
	// message.execute, from dispatch on, and may come before or after the node returns. Its span is made when it comes,
	// back at the dispatch, as every phase's is.
	phaseFirstToken = "first_token"
	// sendsMost bounds the sends followed at once; sendsLongest is when one that never finished is let go.
	sendsMost    = 256
	sendsLongest = 10 * time.Minute
)

// sendPhases are the child spans: the phase that starts each, the one that ends it, and the span's name.
var sendPhases = []struct{ from, to, name string }{
	{phaseReceived, phaseProcessing, spanProcessing},
	{"admission_started", "admission_done", spanAdmission},
	{"params_started", "params_done", spanPrepare},
	{phaseDispatched, phaseDelivered, spanDeliver},
	{phaseDispatched, phaseFirstToken, spanExecute},
}

// SendOrigin is where a send's spans start: the span of the request that brought it, when the hub continued its
// caller's trace (Request), and the send's trace id, the one its send_timing lines carry (proto.SendTraceID). The zero
// SendOrigin starts a trace of its own with no id.
type SendOrigin struct {
	parent trace.SpanContext
	id     string
}

// SendFrom is the origin of a send that a request running with ctx brought, whose lines carry the trace id id.
func SendFrom(ctx context.Context, id string) SendOrigin {
	return SendOrigin{parent: trace.SpanContextFromContext(ctx), id: id}
}

// sendFlight is one send followed: when the hub received it, when each phase was marked, and its span once it went
// ahead (nil before). ended: the span has ended (the node returned) and the send is followed on only for its first
// token.
type sendFlight struct {
	start time.Time
	ctx   context.Context
	root  trace.Span
	marks map[string]time.Time
	ended bool
}

// sends are the sends in flight, by the hub's key for each.
type sends struct {
	mu      sync.Mutex
	flights map[any]*sendFlight
}

// SendPhase notes that the hub's send key, from origin, reached phase, ok or not, elapsed after the hub received it,
// while telemetry runs: the latency histograms, and the send's spans. key is the hub's own value for the send (its
// *hubttft.Timing), told apart by identity and never sent anywhere; origin is the same for each of its phases.
func SendPhase(key any, origin SendOrigin, phase string, elapsed time.Duration, ok bool) {
	r := current.Load()
	if r == nil || key == nil || elapsed < 0 {
		return
	}
	if in := r.inst; in != nil {
		switch {
		case phase == phaseProcessing:
			in.feedback.Record(context.Background(), elapsed.Milliseconds())
		case phase == phaseDelivered && ok:
			in.execution.Record(context.Background(), elapsed.Milliseconds())
		}
	}
	if r.tracer != nil {
		r.sends.mark(r.tracer, key, origin, phase, time.Now(), elapsed, ok)
	}
}

// mark notes phase of the send key at now, elapsed after its receipt. The send's span starts once it goes ahead (told
// Processing, or handed to a node), back at its receipt, under origin's request span when it has one, with the phases
// marked before it; it ends when the node returns. A send the node took is followed on until its first token, for
// message.execute.
func (s *sends) mark(tracer trace.Tracer, key any, origin SendOrigin, phase string, now time.Time, elapsed time.Duration,
	ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
	fl := s.flights[key]
	if fl == nil {
		if phase == phaseFirstToken || !s.room() {
			return // the first token of a send not followed, or too many at once: not followed
		}
		fl = &sendFlight{start: now.Add(-elapsed), marks: map[string]time.Time{}}
		if s.flights == nil {
			s.flights = map[any]*sendFlight{}
		}
		s.flights[key] = fl
	}
	at := fl.start.Add(elapsed)
	fl.marks[phase] = at
	if fl.root == nil {
		if phase != phaseProcessing && phase != phaseDispatched {
			return
		}
		parent := context.Background()
		if origin.parent.IsValid() {
			parent = trace.ContextWithSpanContext(parent, origin.parent)
		}
		fl.ctx, fl.root = tracer.Start(parent, spanSend, trace.WithTimestamp(fl.start),
			trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(attribute.String(keySendTrace.name, origin.id)))
		for _, p := range sendPhases { // what ended before it went ahead
			from, began := fl.marks[p.from]
			to, ended := fl.marks[p.to]
			if began && ended && p.to != phase {
				_, child := tracer.Start(fl.ctx, p.name, trace.WithTimestamp(from))
				outcome(child, true)
				child.End(trace.WithTimestamp(to))
			}
		}
	}
	for _, p := range sendPhases {
		if p.to != phase {
			continue
		}
		from, seen := fl.marks[p.from]
		if !seen {
			continue
		}
		_, child := tracer.Start(fl.ctx, p.name, trace.WithTimestamp(from))
		outcome(child, ok)
		child.End(trace.WithTimestamp(at))
	}
	_, tokened := fl.marks[phaseFirstToken]
	switch {
	case phase == phaseDelivered:
		outcome(fl.root, ok)
		fl.root.End(trace.WithTimestamp(at))
		fl.ended = true
		if !ok || tokened {
			delete(s.flights, key)
		}
	case phase == phaseFirstToken && fl.ended:
		delete(s.flights, key)
	}
}

// room says whether one more send can be followed: under sendsMost, letting go of one that only waits for its first
// token if need be.
func (s *sends) room() bool {
	if len(s.flights) < sendsMost {
		return true
	}
	for key, fl := range s.flights {
		if fl.ended {
			delete(s.flights, key)
			return true
		}
	}
	return false
}

// sweep ends the sends that never finished, at their last mark, and lets go of those whose first token never came.
func (s *sends) sweep(now time.Time) {
	for key, fl := range s.flights {
		if now.Sub(fl.start) < sendsLongest {
			continue
		}
		last := fl.start
		for _, at := range fl.marks {
			last = maxTime(last, at)
		}
		if fl.root != nil && !fl.ended { // one that never went ahead leaves no span
			fl.root.SetAttributes(attribute.String(keySendOutcome.name, "unfinished"))
			fl.root.End(trace.WithTimestamp(last))
		}
		delete(s.flights, key)
	}
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// outcome sets a span's outcome: ok, or failed with the error status (no description: it would be free text).
func outcome(span trace.Span, ok bool) {
	if ok {
		span.SetAttributes(attribute.String(keySendOutcome.name, "ok"))
		return
	}
	span.SetAttributes(attribute.String(keySendOutcome.name, "failed"))
	span.SetStatus(codes.Error, "")
}

// SendTrace is the span of the hub's send key as a W3C traceparent once the send went ahead, while it is sampled; ""
// otherwise. The hub's call handing the send to a node carries it (rpc.WithTrace), and the node's span of the send
// starts under it (NodeSendTiming). It is the hub's own span only, never a value from outside.
func SendTrace(key any) string {
	r := current.Load()
	if r == nil || r.tracer == nil || key == nil {
		return ""
	}
	r.sends.mu.Lock()
	defer r.sends.mu.Unlock()
	if fl := r.sends.flights[key]; fl != nil && fl.root != nil {
		return traceparent(fl.root.SpanContext())
	}
	return ""
}
