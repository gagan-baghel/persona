package spendcap

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type callerKey struct{}
type priorityKey struct{}
type limiterKey struct{}

type callerMeta struct {
	class  string
	source string
}

// WithCaller attaches caller classification ("interactive", "background",
// "extension", "agent") and an attribution source label (e.g. "purpose:inbox.triage")
// to ctx for spending cap enforcement and breakdown reporting.
func WithCaller(ctx context.Context, class, source string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, callerKey{}, callerMeta{class: class, source: source})
}

// CallerFromContext reads the caller class and source attached to ctx.
func CallerFromContext(ctx context.Context) (class, source string) {
	if ctx == nil {
		return "", ""
	}
	if m, ok := ctx.Value(callerKey{}).(callerMeta); ok {
		return m.class, m.source
	}
	return "", ""
}

// WithPriority attaches a priority level ("normal" or "p0") to ctx.
// When SpendingCapPolicy.ExemptP0 is true, "p0" calls bypass blocking while
// still being accounted in window totals.
func WithPriority(ctx context.Context, priority string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, priorityKey{}, priority)
}

// PriorityFromContext returns the caller priority attached to ctx (default "normal").
func PriorityFromContext(ctx context.Context) string {
	if ctx == nil {
		return assistantwire.SpendingCapPriorityNormal
	}
	if p, ok := ctx.Value(priorityKey{}).(string); ok && p != "" {
		return p
	}
	return assistantwire.SpendingCapPriorityNormal
}

// WithLimiter binds an explicit Limiter to ctx so isolated tests can inject a
// dedicated fake-clock Limiter without mutating the process-wide Default().
func WithLimiter(ctx context.Context, l *Limiter) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, limiterKey{}, l)
}

// LimiterFromContext returns the Limiter bound to ctx, or nil when none is set.
func LimiterFromContext(ctx context.Context) *Limiter {
	if ctx == nil {
		return nil
	}
	l, _ := ctx.Value(limiterKey{}).(*Limiter)
	return l
}
