package outboundhook

import (
	"context"
	"errors"
	"log"
	"reflect"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// Default bounded budgets. A hook runs on the send path, so each budget is
// deliberately short and is enforced independently per provider.
const (
	// DefaultEnforceTimeout bounds a prepare call whose candidate is eligible
	// for adoption on the authoritative send path.
	DefaultEnforceTimeout = 4 * time.Second
	// DefaultShadowTimeout bounds a prepare call that only observes or compares
	// a candidate and must never delay the enforced path.
	DefaultShadowTimeout = 2 * time.Second
	// DefaultObserveTimeout bounds a best-effort delivery observation.
	DefaultObserveTimeout = 5 * time.Second
)

// Logf is the logging sink used for provider faults. Implementations must not
// include request text: the dispatcher itself logs only the provider identity
// and a fixed fault classification.
type Logf func(format string, args ...any)

// Option configures a Dispatcher.
type Option func(*Dispatcher)

// WithEnforceTimeout overrides the enforced prepare budget.
func WithEnforceTimeout(d time.Duration) Option {
	return func(x *Dispatcher) { x.enforceTimeout = d }
}

// WithShadowTimeout overrides the shadow prepare budget.
func WithShadowTimeout(d time.Duration) Option {
	return func(x *Dispatcher) { x.shadowTimeout = d }
}

// WithObserveTimeout overrides the observe budget.
func WithObserveTimeout(d time.Duration) Option {
	return func(x *Dispatcher) { x.observeTimeout = d }
}

// WithLogf replaces the fault logger. The default writes through the standard
// logger. Tests inject a quiet or capturing sink.
func WithLogf(logf Logf) Option {
	return func(x *Dispatcher) {
		if logf != nil {
			x.logf = logf
		}
	}
}

// WithProviderSource supplies the current providers on every prepare/observe
// snapshot. It is for a host whose providers come and go (extension processes
// restart on reconcile): the source re-resolves the live caller each call, so
// a provider bound to a stopped process is never retained. Static Register
// providers are kept alongside the sourced ones. The source is called without
// the dispatcher lock; it must be cheap and safe for concurrent use.
func WithProviderSource(source func() []outboundhookwire.Provider) Option {
	return func(x *Dispatcher) {
		if source != nil {
			x.source = source
		}
	}
}

// registeredProvider pairs a provider with the identity captured once at
// registration. The id is immutable and is the only identity the fault paths
// use, so a provider whose ID blocks or panics can never be re-entered on a
// timeout or error path.
type registeredProvider struct {
	id       outboundhookwire.ProviderID
	provider outboundhookwire.Provider
}

// Dispatcher fans a request out to registered Providers and isolates every
// provider from the send path.
//
// The core invariant is that a hook can never block or break a send: each
// provider gets its own timeout, and a timeout, error or panic is logged and
// bypassed without touching the other providers or returning an error to the
// caller. Prepare results are candidates only; adoption and validation remain
// the caller's responsibility through the visible-write airlock.
//
// A Dispatcher is safe for concurrent use. Providers are invoked in
// registration order for Prepare so candidate ordering is deterministic.
type Dispatcher struct {
	mu             sync.RWMutex
	providers      []registeredProvider
	source         func() []outboundhookwire.Provider
	enforceTimeout time.Duration
	shadowTimeout  time.Duration
	observeTimeout time.Duration
	logf           Logf
}

// NewDispatcher builds a Dispatcher with the default budgets.
func NewDispatcher(opts ...Option) *Dispatcher {
	d := &Dispatcher{
		enforceTimeout: DefaultEnforceTimeout,
		shadowTimeout:  DefaultShadowTimeout,
		observeTimeout: DefaultObserveTimeout,
		logf:           log.Printf,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(d)
		}
	}
	if d.logf == nil {
		d.logf = func(string, ...any) {}
	}
	return d
}

// Register adds a provider. Providers are kept in registration order. The
// provider id is read exactly once here and cached; it is never called again on
// a failure or timeout path.
func (d *Dispatcher) Register(p outboundhookwire.Provider) {
	if p == nil {
		return
	}
	entry := registeredProvider{id: outboundhookwire.ProviderID(p.ID()), provider: p}
	d.mu.Lock()
	d.providers = append(d.providers, entry)
	d.mu.Unlock()
}

// Providers returns a copy of the registered providers in order.
func (d *Dispatcher) Providers() []outboundhookwire.Provider {
	entries := d.entries()
	out := make([]outboundhookwire.Provider, len(entries))
	for i, e := range entries {
		out[i] = e.provider
	}
	return out
}

// entries returns a snapshot of the registered providers with their cached ids,
// followed by the current providers from the optional source. The source runs
// outside the lock so a slow or re-entrant source cannot block registration.
func (d *Dispatcher) entries() []registeredProvider {
	d.mu.RLock()
	out := make([]registeredProvider, len(d.providers))
	copy(out, d.providers)
	source := d.source
	d.mu.RUnlock()
	if source == nil {
		return out
	}
	for _, p := range source() {
		if p == nil {
			continue
		}
		out = append(out, registeredProvider{id: outboundhookwire.ProviderID(p.ID()), provider: p})
	}
	return out
}

// Prepare runs every provider under the enforced budget and returns their
// successful candidates in registration order. A provider that times out,
// errors or panics is skipped; the returned slice never includes an error and
// never blocks beyond the per-provider budget.
func (d *Dispatcher) Prepare(ctx context.Context, req outboundhookwire.PrepareRequest) []outboundhookwire.PrepareResult {
	return d.prepare(contextOrBackground(ctx), req, d.enforceTimeout)
}

// PrepareWithTimeout runs every provider under timeout (falling back to the
// dispatcher's configured enforce timeout when timeout <= 0).
func (d *Dispatcher) PrepareWithTimeout(ctx context.Context, req outboundhookwire.PrepareRequest, timeout time.Duration) []outboundhookwire.PrepareResult {
	if timeout <= 0 {
		timeout = d.enforceTimeout
	}
	return d.prepare(contextOrBackground(ctx), req, timeout)
}

// PrepareShadow runs every provider under the shorter shadow budget. It has the
// same fail-open semantics as Prepare; its results are for comparison or
// observation and are not adopted by the caller.
func (d *Dispatcher) PrepareShadow(ctx context.Context, req outboundhookwire.PrepareRequest) []outboundhookwire.PrepareResult {
	return d.prepare(contextOrBackground(ctx), req, d.shadowTimeout)
}

func (d *Dispatcher) prepare(parent context.Context, req outboundhookwire.PrepareRequest, timeout time.Duration) []outboundhookwire.PrepareResult {
	entries := d.entries()
	results := make([]outboundhookwire.PrepareResult, 0, len(entries))
	for _, entry := range entries {
		if parent.Err() != nil {
			// The send path went away; do not start more providers.
			break
		}
		res, ok := d.callPrepare(parent, entry, req, timeout)
		if ok {
			results = append(results, res)
		}
	}
	return results
}

// prepareOutcome carries one provider call's result across the worker boundary.
//
// fault is the sanitized, fixed classification computed inside the worker. It
// is a plain string so the caller goroutine never invokes provider-controlled
// error methods (errors.Is/Unwrap) that could block or panic outside the
// worker's timeout and recovery. An empty fault means the call succeeded.
type prepareOutcome struct {
	res      outboundhookwire.PrepareResult
	fault    string
	panicked bool
}

// callPrepare invokes one provider under an independent hard budget. The call
// runs in a worker so a provider that ignores its context still cannot hold the
// send path past the timeout. The worker's own panic is recovered here.
func (d *Dispatcher) callPrepare(parent context.Context, entry registeredProvider, req outboundhookwire.PrepareRequest, timeout time.Duration) (outboundhookwire.PrepareResult, bool) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	outcomeCh := make(chan prepareOutcome, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				d.logf("outboundhook: provider %q prepare panicked: %s", string(entry.id), panicClass(r))
				outcomeCh <- prepareOutcome{panicked: true}
			}
		}()
		res, err := entry.provider.Prepare(ctx, req)
		if err == nil && res.ProviderID == "" {
			res.ProviderID = entry.id
		}
		// Classify inside the worker: faultClass calls errors.Is, which can
		// invoke provider-controlled Is/Unwrap. Computing it here keeps a
		// blocking or panicking classifier inside the timeout/recovery
		// boundary rather than on the caller goroutine.
		fault := ""
		if err != nil {
			fault = faultClass(err)
		}
		outcomeCh <- prepareOutcome{res: res, fault: fault}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case out := <-outcomeCh:
		if out.panicked {
			return outboundhookwire.PrepareResult{}, false
		}
		if out.fault != "" {
			// out.fault is already a pure, sanitized string; the caller never
			// touches the provider error object or its Is/Unwrap methods.
			d.logf("outboundhook: provider %q prepare failed: %s", string(entry.id), out.fault)
			return outboundhookwire.PrepareResult{}, false
		}
		return out.res, true
	case <-timer.C:
		d.logf("outboundhook: provider %q prepare timed out after %s: %s",
			string(entry.id), timeout, faultDeadlineExceeded)
		return outboundhookwire.PrepareResult{}, false
	case <-parent.Done():
		return outboundhookwire.PrepareResult{}, false
	}
}

// Observe dispatches a delivery event asynchronously and best effort. It returns
// immediately: observation must never delay or fail the send. Each provider is
// isolated with its own budget and recovery; a faulty observer does not affect
// the others.
func (d *Dispatcher) Observe(ctx context.Context, ev outboundhookwire.ObserveEvent) {
	entries := d.entries()
	if len(entries) == 0 {
		return
	}
	// Detach from the request's cancellation: the event is recorded after the
	// send, when the request context may already be done. Preserve values while
	// dropping the deadline, then bound each observer with its own timeout.
	detached := context.WithoutCancel(contextOrBackground(ctx))
	go d.observeAll(detached, entries, ev)
}

func (d *Dispatcher) observeAll(parent context.Context, entries []registeredProvider, ev outboundhookwire.ObserveEvent) {
	var wg sync.WaitGroup
	for _, entry := range entries {
		wg.Add(1)
		go func(entry registeredProvider) {
			defer wg.Done()
			d.callObserve(parent, entry, ev)
		}(entry)
	}
	wg.Wait()
}

func (d *Dispatcher) callObserve(parent context.Context, entry registeredProvider, ev outboundhookwire.ObserveEvent) {
	ctx, cancel := context.WithTimeout(parent, d.observeTimeout)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				d.logf("outboundhook: provider %q observe panicked: %s", string(entry.id), panicClass(r))
			}
		}()
		if err := entry.provider.Observe(ctx, ev); err != nil {
			d.logf("outboundhook: provider %q observe failed: %s", string(entry.id), faultClass(err))
		}
	}()

	timer := time.NewTimer(d.observeTimeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		d.logf("outboundhook: provider %q observe timed out after %s: %s",
			string(entry.id), d.observeTimeout, faultDeadlineExceeded)
	case <-parent.Done():
	}
}

// faultDeadlineExceeded is the fixed classification for a budget that elapsed
// before the provider returned.
const faultDeadlineExceeded = "deadline_exceeded"

// faultClass returns a fixed, bounded classification for a provider error. It
// deliberately never includes err.Error(): an untrusted provider's error text
// can be an upstream response body that echoes the outbound request (see
// docs/lessons/assistant.md "Filter tier candidates ..."), so logging it could
// write private outbound content to the server log. The dynamic part is only
// the concrete Go type, which carries no message value.
func faultClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "context_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return faultDeadlineExceeded
	default:
		return "error(" + reflect.TypeOf(err).String() + ")"
	}
}

// panicClass returns a fixed, bounded classification for a recovered panic. It
// uses only the panic value's concrete type and never formats the value itself,
// because a panicked provider may embed outbound text in its message.
func panicClass(r any) string {
	if r == nil {
		return "panic(nil)"
	}
	return "panic(" + reflect.TypeOf(r).String() + ")"
}

// contextOrBackground returns ctx when non-nil, otherwise Background.
func contextOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
