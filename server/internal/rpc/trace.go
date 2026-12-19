package rpc

import "context"

// A request may carry a trace: the W3C traceparent ("00-<trace id>-<span id>-<flags>") of the span it belongs to, in
// the envelope's optional "trace" field, so the program answering it can start its own span under the caller's
// (telemetry). The field is written only for a call whose context has one (WithTrace) and handed to a handler only
// by a peer that accepts traces (Peer.AcceptTrace): the connection to the program whose trace this one continues.
// It goes before params, so a peer from before it never reads the line through its fast path (canonicalEnvelope
// wants params right after the method) and encoding/json skips it as an unknown field.

const traceMid = `","trace":"`

type traceKey struct{}

type callerTraceKey struct{}

// WithTrace is ctx with the trace the calls made with it carry: traceparent, a W3C traceparent of version 00. Only a
// Persona program's own span belongs here (the hub's send, a manager passing on what the hub sent), never a value a
// client, an extension or a model gave. One that is not valid is not carried, and "" carries none.
func WithTrace(ctx context.Context, traceparent string) context.Context {
	if !validTraceparent(traceparent) {
		traceparent = ""
	}
	if traceparent == traceOf(ctx) {
		return ctx
	}
	return context.WithValue(ctx, traceKey{}, traceparent)
}

func traceOf(ctx context.Context) string {
	s, _ := ctx.Value(traceKey{}).(string)
	return s
}

// CallerTrace is the trace the request a handler answers carried, when its peer accepts traces (Peer.AcceptTrace)
// and the value was a valid traceparent; "" otherwise. It is for telemetry only: a span's parent, never a key, an id
// or a decision. It is not passed on by itself: a call carries it only through WithTrace.
func CallerTrace(ctx context.Context) string {
	s, _ := ctx.Value(callerTraceKey{}).(string)
	return s
}

// withCallerTrace is the handler's context for m: with its trace when p accepts traces.
func (p *Peer) withCallerTrace(ctx context.Context, m message) context.Context {
	if !p.AcceptTrace || !validTraceparent(m.Trace) {
		return ctx
	}
	return context.WithValue(ctx, callerTraceKey{}, m.Trace)
}

// traceField is what goes between a call's method and its params: the trace field when it carries one.
func traceField(trace string) string {
	if trace == "" {
		return eventMid
	}
	return traceMid + trace + eventMid
}

// validTraceparent says whether s is a W3C traceparent of version 00, lowercase, with ids that are not all zero:
// "00-" 32 hex digits "-" 16 hex digits "-" 2 hex digits. Nothing else is carried or accepted, so the field is always
// plain ASCII the envelope holds as it is.
func validTraceparent(s string) bool {
	if len(s) != 55 || s[:3] != "00-" || s[35] != '-' || s[52] != '-' {
		return false
	}
	return lowerHex(s[3:35], true) && lowerHex(s[36:52], true) && lowerHex(s[53:], false)
}

// lowerHex says whether s is lowercase hex digits, and not all zero when nonZero.
func lowerHex(s string, nonZero bool) bool {
	zero := true
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '0':
		case '1' <= c && c <= '9' || 'a' <= c && c <= 'f':
			zero = false
		default:
			return false
		}
	}
	return !nonZero || !zero
}
