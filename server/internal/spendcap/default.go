package spendcap

import (
	"context"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/aiwire"
)

var defaultLimiter atomic.Pointer[Limiter]

func init() {
	defaultLimiter.Store(New())
}

// Default returns the process-wide spending cap Limiter used when no per-context
// Limiter is injected via WithLimiter.
func Default() *Limiter {
	if l := defaultLimiter.Load(); l != nil {
		return l
	}
	fresh := New()
	if defaultLimiter.CompareAndSwap(nil, fresh) {
		return fresh
	}
	return defaultLimiter.Load()
}

// SwapDefaultForTest replaces Default() with l until t ends, for cross-package
// tests that exercise the default seam without leaking state to later tests.
func SwapDefaultForTest(t interface{ Cleanup(func()) }, l *Limiter) {
	if l == nil {
		l = New()
	}
	prev := defaultLimiter.Swap(l)
	t.Cleanup(func() {
		defaultLimiter.Store(prev)
	})
}

func activeLimiter(ctx context.Context) *Limiter {
	if l := LimiterFromContext(ctx); l != nil {
		return l
	}
	return Default()
}

// BeginModelCall admits a model call on the context-scoped or default Limiter
// and reserves an in-flight call slot until the returned finish callback runs.
func BeginModelCall(ctx context.Context, model, route string) (func(resolvedModel string, usage aiwire.Usage, ran bool, failed bool), error) {
	return activeLimiter(ctx).BeginModelCall(ctx, model, route)
}

// CheckModelCall checks the context-scoped or default Limiter for a model call.
func CheckModelCall(ctx context.Context, model, route string) error {
	return activeLimiter(ctx).CheckModelCall(ctx, model, route)
}

// RecordModelCall records a completed or attempted model call on the
// context-scoped or default Limiter.
func RecordModelCall(ctx context.Context, model, route string, usage aiwire.Usage, failed bool) {
	activeLimiter(ctx).RecordModelCall(ctx, model, route, usage, failed)
}

// AdmitAgentRun atomically checks and counts an Agent start or turn dispatch on
// the context-scoped or default Limiter.
func AdmitAgentRun(ctx context.Context, machine, source string) error {
	return activeLimiter(ctx).AdmitAgentRun(ctx, machine, source)
}

// RecordAgentUsage records positive token deltas reported for Agent usage on the
// context-scoped or default Limiter.
func RecordAgentUsage(ctx context.Context, machine, model, agent string, input, output, cacheRead, cacheWrite, cacheWrite1h int64) {
	activeLimiter(ctx).RecordAgentUsage(ctx, machine, model, agent, input, output, cacheRead, cacheWrite, cacheWrite1h)
}
