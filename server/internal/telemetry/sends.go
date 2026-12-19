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
// child span per phase; one that never does (a duplicate joining the first) leaves none.
const (
	phaseReceived   = "hub_received"
	phaseProcessing = "processing_sent"
	phaseDispatched = "dispatch_started"
	phaseDelivered  = "node_returned"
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
}

// sendFlight is one send followed: when the hub received it, when each phase was marked, and its span once it went
// ahead (nil before).
type sendFlight struct {
	start time.Time
	ctx   context.Context
	root  trace.Span
	marks map[string]time.Time
}

// sends are the sends in flight, by the hub's key for each.
type sends struct {
	mu      sync.Mutex
	flights map[any]*sendFlight
}

// SendPhase notes that the hub's send key reached phase, ok or not, elapsed after the hub received it, while telemetry
// runs: the latency histograms, and the send's spans. key is the hub's own value for the send (its *hubttft.Timing),
// told apart by identity and never sent anywhere.
func SendPhase(key any, phase string, elapsed time.Duration, ok bool) {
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
		r.sends.mark(r.tracer, key, phase, time.Now(), elapsed, ok)
	}
}

// mark notes phase of the send key at now, elapsed after its receipt. The send's span starts once it goes ahead (told
// Processing, or handed to a node), back at its receipt, with the phases marked before it; it ends when the node
// returns.
func (s *sends) mark(tracer trace.Tracer, key any, phase string, now time.Time, elapsed time.Duration, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
	fl := s.flights[key]
	if fl == nil {
		if len(s.flights) >= sendsMost {
			return // too many at once: not followed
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
		fl.ctx, fl.root = tracer.Start(context.Background(), spanSend, trace.WithTimestamp(fl.start),
			trace.WithSpanKind(trace.SpanKindServer))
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
	if phase == phaseDelivered {
		outcome(fl.root, ok)
		fl.root.End(trace.WithTimestamp(at))
		delete(s.flights, key)
	}
}

// sweep ends the sends that never finished, at their last mark.
func (s *sends) sweep(now time.Time) {
	for key, fl := range s.flights {
		if now.Sub(fl.start) < sendsLongest {
			continue
		}
		last := fl.start
		for _, at := range fl.marks {
			last = maxTime(last, at)
		}
		if fl.root != nil { // one that never went ahead leaves no span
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
