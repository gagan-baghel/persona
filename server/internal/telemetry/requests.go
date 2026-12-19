package telemetry

import (
	"context"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// A request the hub serves can continue the trace its caller started (a web page's operation, docs/server/server.md
// "Operations"): the hub hands over the W3C traceparent header of a request from one of the user's own full devices
// only, and Request takes it only when it is one well-formed version-00 header and that device has not used up
// requestsMost in the minute. The trace is only sent on: nothing logs it or decides anything by it, and nothing the
// server sends out carries it (no propagator is set, so a model's, a connector's or an extension's request gets none).
const requestsMost = 120

// requestBudget counts each device's traced requests in the current minute of the clock.
type requestBudget struct {
	mu     sync.Mutex
	minute time.Time
	used   map[string]int
}

// take says whether device may have one more traced request at now, and counts it.
func (b *requestBudget) take(device string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if minute := now.Truncate(time.Minute); !minute.Equal(b.minute) {
		b.minute, b.used = minute, map[string]int{}
	}
	if b.used[device] >= requestsMost {
		return false
	}
	b.used[device]++
	return true
}

// Request starts the span of a request the hub serves, "<METHOD> <route>" with route its mux pattern, when traces are
// sent, device is the user's own full device it came from ("" for any other caller) and its traceparent names the trace
// that device started: the span continues it, and the request returned carries it to what it starts (a send's spans,
// SendFrom). Otherwise r comes back as it was and done does nothing. done ends the span with the response's status.
func Request(r *http.Request, device, route string) (*http.Request, func(status int)) {
	run := current.Load()
	if run == nil || run.tracer == nil || device == "" {
		return r, untraced
	}
	parent, ok := remoteParent(r.Header.Values("traceparent"))
	if !ok || !run.requests.take(device, time.Now()) {
		return r, untraced
	}
	route = strings.TrimPrefix(route, r.Method+" ")
	ctx, span := run.tracer.Start(trace.ContextWithRemoteSpanContext(r.Context(), parent), r.Method+" "+route,
		trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(attribute.String(keyRoute.name, route)))
	return r.WithContext(ctx), func(status int) {
		span.SetAttributes(attribute.Int(keyStatus.name, status))
		if status >= 500 {
			span.SetStatus(codes.Error, "")
		}
		span.End()
	}
}

func untraced(int) {}

// ItemsRead tags the span of a request for a session's items (GET /api/v1/sessions/{mid}/{sid}/items, Request) with
// which read it is and how the hub's cache answered it (sessioncache.Answer), so the slow ones can be told apart by
// kind; cache "" is left out. A request that is not traced is left as it is.
func ItemsRead(ctx context.Context, read, cache string) {
	span := trace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(attribute.String(keyItemsRead.name, read))
	if cache != "" {
		span.SetAttributes(attribute.String(keyItemsCache.name, cache))
	}
}

// remoteParent is the span a request's traceparent names: exactly one header of version 00, lowercase hex ids that are
// not all zero, and of its flags only whether it was sampled. Anything else (tracestate and baggage included) names
// none.
func remoteParent(values []string) (trace.SpanContext, bool) {
	if len(values) != 1 {
		return trace.SpanContext{}, false
	}
	parts := strings.Split(values[0], "-")
	if len(parts) != 4 || parts[0] != "00" || !lowerHex(parts[1], 32) || !lowerHex(parts[2], 16) || !lowerHex(parts[3], 2) {
		return trace.SpanContext{}, false
	}
	traceID, errTrace := trace.TraceIDFromHex(parts[1])
	spanID, errSpan := trace.SpanIDFromHex(parts[2])
	flags, _ := hex.DecodeString(parts[3]) // lowerHex: two hex digits
	if errTrace != nil || errSpan != nil {
		return trace.SpanContext{}, false // all zeros
	}
	return trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID,
		TraceFlags: trace.TraceFlags(flags[0]) & trace.FlagsSampled, Remote: true}), true
}

// lowerHex says whether s is n lowercase hex digits.
func lowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
