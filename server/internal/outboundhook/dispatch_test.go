package outboundhook_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// secretOutboundSentinel stands in for private outbound text an untrusted
// provider could echo inside an error or panic. It must never appear in logs.
const secretOutboundSentinel = "SECRET_OUTBOUND_TEXT_DO_NOT_LOG"

// ---- test helpers -----------------------------------------------------------

type logCapture struct {
	mu     sync.Mutex
	lines  []string
	notify chan struct{}
}

func newLogCapture() *logCapture {
	return &logCapture{notify: make(chan struct{}, 16)}
}

func (l *logCapture) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	l.mu.Lock()
	l.lines = append(l.lines, line)
	l.mu.Unlock()
	select {
	case l.notify <- struct{}{}:
	default:
	}
}

func (l *logCapture) contains(want string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.lines {
		if strings.Contains(line, want) {
			return true
		}
	}
	return false
}

// snapshot returns a copy of every captured line.
func (l *logCapture) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// waitFor blocks until a log line containing want is recorded or the deadline
// passes. It is channel-driven rather than a fixed sleep poll.
func (l *logCapture) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		if l.contains(want) {
			return
		}
		select {
		case <-l.notify:
		case <-deadline:
			l.mu.Lock()
			lines := append([]string(nil), l.lines...)
			l.mu.Unlock()
			t.Fatalf("timed out waiting for log line containing %q; got %v", want, lines)
		}
	}
}

func newDispatcher(t *testing.T, opts ...outboundhook.Option) (*outboundhook.Dispatcher, *logCapture) {
	t.Helper()
	logs := newLogCapture()
	all := make([]outboundhook.Option, 0, len(opts)+1)
	all = append(all, outboundhook.WithLogf(logs.logf))
	all = append(all, opts...)
	return outboundhook.NewDispatcher(all...), logs
}

func sampleRequest() outboundhookwire.PrepareRequest {
	return outboundhookwire.PrepareRequest{
		Surface:        outboundhookwire.SurfaceMessage,
		Purpose:        outboundhookwire.PurposeInform,
		Channel:        outboundhookwire.ChannelIM,
		Origin:         outboundhookwire.OriginMain,
		Audience:       outboundhookwire.AudienceEngineer,
		PrivacyScope:   outboundhookwire.PrivacyInternalWorkspace,
		Text:           "Original text",
		Lang:           "en",
		RecipientCount: 1,
	}
}

// scriptedProvider returns a fixed prepare result/error and records calls.
type scriptedProvider struct {
	id          string
	mu          sync.Mutex
	prepareN    int
	observeN    int
	prepareFn   func(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error)
	observeFn   func(context.Context, outboundhookwire.ObserveEvent) error
	observeGot  outboundhookwire.ObserveEvent
	observeSeen chan struct{}
}

func (p *scriptedProvider) ID() string { return p.id }

func (p *scriptedProvider) Prepare(ctx context.Context, req outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	p.mu.Lock()
	p.prepareN++
	fn := p.prepareFn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return outboundhookwire.PrepareResult{}, nil
}

func (p *scriptedProvider) Observe(ctx context.Context, ev outboundhookwire.ObserveEvent) error {
	p.mu.Lock()
	p.observeN++
	p.observeGot = ev
	fn := p.observeFn
	seen := p.observeSeen
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, ev)
	}
	if seen != nil {
		select {
		case seen <- struct{}{}:
		default:
		}
	}
	return nil
}

func (p *scriptedProvider) prepareCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.prepareN
}

func (p *scriptedProvider) observeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.observeN
}

func (p *scriptedProvider) observed() outboundhookwire.ObserveEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.observeGot
}

// panicProvider panics on every call.
type panicProvider struct{ id string }

func (p *panicProvider) ID() string { return p.id }
func (p *panicProvider) Prepare(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	panic("prepare boom")
}
func (p *panicProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	panic("observe boom")
}

// hangProvider ignores context cancellation and blocks until released, so the
// dispatcher's hard timeout (not the provider's cooperation) must bound it.
type hangProvider struct {
	id       string
	entered  chan struct{}
	release  chan struct{}
	finished chan struct{}
	once     sync.Once
}

func newHangProvider(id string) *hangProvider {
	return &hangProvider{
		id:       id,
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
		finished: make(chan struct{}),
	}
}

func (p *hangProvider) ID() string { return p.id }

func (p *hangProvider) Prepare(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	p.once.Do(func() { close(p.entered) })
	<-p.release
	close(p.finished)
	return outboundhookwire.PrepareResult{}, nil
}

func (p *hangProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	return nil
}

func (p *hangProvider) releaseAndWait(t *testing.T) {
	t.Helper()
	close(p.release)
	select {
	case <-p.finished:
	case <-time.After(2 * time.Second):
		t.Fatalf("hang provider %s did not finish after release", p.id)
	}
}

// lockingIDProvider holds one mutex for the whole Prepare/Observe call while
// ignoring context cancellation, and ID() tries to take the same mutex. On the
// old dispatcher a timeout re-entered ID() on the caller goroutine and blocked
// forever on the mutex Prepare held; caching the id at registration removes
// that re-entry.
type lockingIDProvider struct {
	id          string
	mu          sync.Mutex
	entered     chan struct{}
	release     chan struct{}
	finished    chan struct{}
	enterOnce   sync.Once
	finishOnce  sync.Once
	releaseOnce sync.Once
}

func newLockingIDProvider(id string) *lockingIDProvider {
	return &lockingIDProvider{
		id:       id,
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
		finished: make(chan struct{}),
	}
}

func (p *lockingIDProvider) ID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.id
}

func (p *lockingIDProvider) Prepare(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.enterOnce.Do(func() { close(p.entered) })
	<-p.release
	p.finishOnce.Do(func() { close(p.finished) })
	return outboundhookwire.PrepareResult{}, nil
}

func (p *lockingIDProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.enterOnce.Do(func() { close(p.entered) })
	<-p.release
	p.finishOnce.Do(func() { close(p.finished) })
	return nil
}

func (p *lockingIDProvider) releaseProvider() {
	p.releaseOnce.Do(func() { close(p.release) })
}

func (p *lockingIDProvider) releaseAndWait(t *testing.T) {
	t.Helper()
	p.releaseProvider()
	select {
	case <-p.finished:
	case <-time.After(2 * time.Second):
		t.Fatalf("locking provider %s did not finish after release", p.id)
	}
}

// secretFaultProvider fails and panics with the same sentinel text so a test
// can prove the raw fault value never reaches the log sink.
type secretFaultProvider struct {
	id string
}

func (p *secretFaultProvider) ID() string { return p.id }

func (p *secretFaultProvider) Prepare(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	if p.id == "secret-error" {
		return outboundhookwire.PrepareResult{}, errors.New(secretOutboundSentinel)
	}
	panic(secretOutboundSentinel)
}

func (p *secretFaultProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	if p.id == "secret-error" {
		return errors.New(secretOutboundSentinel)
	}
	panic(secretOutboundSentinel)
}

// ctxBlockProvider respects cancellation and signals when its call returns.
type ctxBlockProvider struct {
	id       string
	finished chan struct{}
}

func newCtxBlockProvider(id string) *ctxBlockProvider {
	return &ctxBlockProvider{id: id, finished: make(chan struct{})}
}

func (p *ctxBlockProvider) ID() string { return p.id }

func (p *ctxBlockProvider) Prepare(ctx context.Context, _ outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	<-ctx.Done()
	close(p.finished)
	return outboundhookwire.PrepareResult{}, ctx.Err()
}

func (p *ctxBlockProvider) Observe(ctx context.Context, _ outboundhookwire.ObserveEvent) error {
	<-ctx.Done()
	close(p.finished)
	return ctx.Err()
}

// orderRecorder records provider invocation order.
type orderRecorder struct {
	mu  sync.Mutex
	ids []string
}

func (r *orderRecorder) add(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, id)
}

func (r *orderRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.ids))
	copy(out, r.ids)
	return out
}

func healthyProvider(id string, recorder *orderRecorder) *scriptedProvider {
	return &scriptedProvider{
		id: id,
		prepareFn: func(_ context.Context, req outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
			if recorder != nil {
				recorder.add(id)
			}
			return outboundhookwire.PrepareResult{
				Text:  "candidate-" + id,
				Model: "model-" + id,
			}, nil
		},
	}
}

// ---- Prepare tests ----------------------------------------------------------

func TestPrepareReturnsRewriteAndAnnotations(t *testing.T) {
	d, _ := newDispatcher(t)
	d.Register(&scriptedProvider{
		id: "ext-a",
		prepareFn: func(_ context.Context, _ outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
			return outboundhookwire.PrepareResult{
				Text: "Rewritten text",
				Annotations: []outboundhookwire.Annotation{{
					Code:     "tone",
					Severity: outboundhookwire.SeveritySoft,
					Message:  "Consider a softer tone",
				}},
				GuardCodes: []string{"guard.one"},
				Model:      "model-x",
			}, nil
		},
	})

	results := d.Prepare(context.Background(), sampleRequest())
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	got := results[0]
	if got.Text != "Rewritten text" {
		t.Errorf("Text = %q", got.Text)
	}
	if got.Model != "model-x" {
		t.Errorf("Model = %q", got.Model)
	}
	if got.ProviderID != "ext-a" {
		t.Errorf("ProviderID = %q, want backfilled ext-a", got.ProviderID)
	}
	if len(got.Annotations) != 1 || got.Annotations[0].Code != "tone" ||
		got.Annotations[0].Severity != outboundhookwire.SeveritySoft ||
		got.Annotations[0].Message != "Consider a softer tone" {
		t.Errorf("unexpected annotations: %+v", got.Annotations)
	}
	if len(got.GuardCodes) != 1 || got.GuardCodes[0] != "guard.one" {
		t.Errorf("unexpected guard codes: %+v", got.GuardCodes)
	}
}

func TestPrepareEmptyResultPassesOriginalThrough(t *testing.T) {
	d, _ := newDispatcher(t)
	d.Register(&scriptedProvider{
		id: "empty",
		prepareFn: func(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
			return outboundhookwire.PrepareResult{}, nil
		},
	})

	req := sampleRequest()
	original := req.Text
	results := d.Prepare(context.Background(), req)
	if len(results) != 1 {
		t.Fatalf("expected the empty candidate to be retained, got %d results", len(results))
	}
	if results[0].Text != "" {
		t.Errorf("empty candidate Text = %q, want empty", results[0].Text)
	}

	// Adoption stays with the caller: an empty candidate means "keep the
	// original", exactly as the visible-write airlock resolves it in PR-3.
	adopted := req.Text
	for _, candidate := range results {
		if candidate.Text != "" {
			adopted = candidate.Text
		}
	}
	if adopted != original {
		t.Errorf("adopted text = %q, want original %q", adopted, original)
	}
}

func TestPrepareWithNoProvidersIsPassthrough(t *testing.T) {
	d := outboundhook.NewDispatcher()
	req := sampleRequest()
	if results := d.Prepare(context.Background(), req); len(results) != 0 {
		t.Fatalf("expected no candidates, got %d", len(results))
	}
}

func TestPrepareTimeoutFailsOpenAndKeepsSiblings(t *testing.T) {
	d, logs := newDispatcher(t, outboundhook.WithEnforceTimeout(40*time.Millisecond))
	slow := newHangProvider("slow")
	good := healthyProvider("good", nil)
	d.Register(slow)
	d.Register(good)

	start := time.Now()
	results := d.Prepare(context.Background(), sampleRequest())
	elapsed := time.Since(start)

	select {
	case <-slow.entered:
	case <-time.After(time.Second):
		t.Fatal("slow provider never started")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("Prepare blocked for %v despite the timeout", elapsed)
	}
	if len(results) != 1 || results[0].ProviderID != "good" {
		t.Fatalf("expected only the healthy sibling, got %+v", results)
	}
	if !logs.contains("timed out") {
		t.Errorf("expected a timeout log line, got %v", logs.lines)
	}

	// Let the abandoned worker finish so the race detector sees a quiescent set.
	slow.releaseAndWait(t)
}

// TestPrepareTimeoutDoesNotReenterBlockingID is the P1 regression: a provider
// whose Prepare holds the same mutex its ID() takes and ignores cancellation
// must not make the timeout path call ID() on the send goroutine. The cached
// registration id lets the timeout return strictly inside its budget; on the
// old providerLabel path this test deadlocked.
func TestPrepareTimeoutDoesNotReenterBlockingID(t *testing.T) {
	d, logs := newDispatcher(t, outboundhook.WithEnforceTimeout(40*time.Millisecond))
	p := newLockingIDProvider("locker")
	t.Cleanup(p.releaseProvider)
	d.Register(p) // ID() is called exactly once here, while the lock is free.

	done := make(chan struct{})
	var elapsed time.Duration
	go func() {
		start := time.Now()
		results := d.Prepare(context.Background(), sampleRequest())
		elapsed = time.Since(start)
		if len(results) != 0 {
			t.Errorf("expected the locked provider to be skipped, got %+v", results)
		}
		close(done)
	}()

	select {
	case <-p.entered:
	case <-time.After(time.Second):
		t.Fatal("locking provider never entered Prepare")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Prepare blocked past its timeout because the failure path re-entered a blocking ID()")
	}
	if elapsed > time.Second {
		t.Fatalf("Prepare took %v, want well under the 40ms budget", elapsed)
	}
	if !logs.contains("timed out") || !logs.contains("locker") {
		t.Fatalf("expected a timeout log naming the cached id, got %v", logs.lines)
	}

	// Release the abandoned worker so the race detector sees a quiescent set.
	p.releaseAndWait(t)
}

func TestPrepareCooperativeTimeoutIsBounded(t *testing.T) {
	d, _ := newDispatcher(t, outboundhook.WithEnforceTimeout(40*time.Millisecond))
	slow := newCtxBlockProvider("cooperative")
	d.Register(slow)

	start := time.Now()
	results := d.Prepare(context.Background(), sampleRequest())
	elapsed := time.Since(start)

	if len(results) != 0 {
		t.Fatalf("expected timed-out provider to be skipped, got %+v", results)
	}
	if elapsed > time.Second {
		t.Fatalf("cooperative timeout took %v", elapsed)
	}
	select {
	case <-slow.finished:
	case <-time.After(time.Second):
		t.Fatal("cooperative provider did not return after cancellation")
	}
}

func TestPrepareProviderErrorFailsOpen(t *testing.T) {
	d, logs := newDispatcher(t)
	bad := &scriptedProvider{
		id: "bad",
		prepareFn: func(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
			return outboundhookwire.PrepareResult{}, errors.New("provider boom")
		},
	}
	good := healthyProvider("good", nil)
	d.Register(bad)
	d.Register(good)

	results := d.Prepare(context.Background(), sampleRequest())
	if len(results) != 1 || results[0].ProviderID != "good" {
		t.Fatalf("expected only the healthy sibling, got %+v", results)
	}
	if !logs.contains("prepare failed") || !logs.contains("bad") {
		t.Errorf("expected a sanitized failure log naming the provider, got %v", logs.lines)
	}
	if !logs.contains("error(*errors.errorString)") {
		t.Errorf("expected a bounded error-type classification, got %v", logs.lines)
	}
	if logs.contains("provider boom") {
		t.Errorf("raw provider error text must not reach the log, got %v", logs.lines)
	}
}

func TestPrepareProviderPanicIsRecovered(t *testing.T) {
	d, logs := newDispatcher(t)
	d.Register(&panicProvider{id: "panicker"})
	good := healthyProvider("good", nil)
	d.Register(good)

	results := d.Prepare(context.Background(), sampleRequest())
	if len(results) != 1 || results[0].ProviderID != "good" {
		t.Fatalf("panic must not stop siblings; got %+v", results)
	}
	if !logs.contains("prepare panicked") || !logs.contains("panicker") {
		t.Errorf("expected a panic log naming the provider, got %v", logs.lines)
	}
}

func TestPreparePreservesRegistrationOrder(t *testing.T) {
	recorder := &orderRecorder{}
	d, _ := newDispatcher(t)
	d.Register(healthyProvider("a", recorder))
	d.Register(healthyProvider("b", recorder))
	d.Register(healthyProvider("c", recorder))

	results := d.Prepare(context.Background(), sampleRequest())
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
	var gotOrder []string
	for _, r := range results {
		gotOrder = append(gotOrder, string(r.ProviderID))
	}
	want := []string{"a", "b", "c"}
	if !equalStrings(gotOrder, want) {
		t.Errorf("result order = %v, want %v", gotOrder, want)
	}
	if callOrder := recorder.snapshot(); !equalStrings(callOrder, want) {
		t.Errorf("call order = %v, want %v", callOrder, want)
	}
}

func TestPrepareShadowUsesShorterBudget(t *testing.T) {
	slow := newHangProvider("shadow-slow")
	d, _ := newDispatcher(t,
		outboundhook.WithEnforceTimeout(5*time.Second),
		outboundhook.WithShadowTimeout(30*time.Millisecond),
	)
	d.Register(slow)

	start := time.Now()
	results := d.PrepareShadow(context.Background(), sampleRequest())
	elapsed := time.Since(start)

	if len(results) != 0 {
		t.Fatalf("expected shadow timeout to skip provider, got %+v", results)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("shadow budget was not the short one: took %v", elapsed)
	}
	slow.releaseAndWait(t)
}

func TestPrepareStopsWhenParentCanceled(t *testing.T) {
	d, _ := newDispatcher(t)
	good := healthyProvider("good", nil)
	d.Register(good)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := d.Prepare(ctx, sampleRequest())
	if len(results) != 0 {
		t.Fatalf("canceled parent must yield no candidates, got %+v", results)
	}
	if n := good.prepareCount(); n != 0 {
		t.Fatalf("provider called %d times after parent cancellation", n)
	}
}

// ---- Observe tests ----------------------------------------------------------

func TestObserveIsAsynchronousAndDeliversEvent(t *testing.T) {
	observed := make(chan outboundhookwire.ObserveEvent, 1)
	release := make(chan struct{})
	finished := make(chan struct{})
	p := &scriptedProvider{
		id: "obs",
		observeFn: func(ctx context.Context, ev outboundhookwire.ObserveEvent) error {
			observed <- ev
			<-release
			close(finished)
			return nil
		},
	}
	d, _ := newDispatcher(t, outboundhook.WithObserveTimeout(5*time.Second))
	d.Register(p)

	returned := make(chan struct{})
	go func() {
		d.Observe(context.Background(), outboundhookwire.ObserveEvent{
			Surface:     outboundhookwire.SurfaceMessage,
			Kind:        outboundhookwire.ObserveSent,
			Channel:     outboundhookwire.ChannelEmail,
			AccountHash: "hash-123",
			DocRef:      "doc-456",
			Timestamp:   time.Unix(1700000000, 0).UTC(),
		})
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("Observe blocked the caller")
	}

	var ev outboundhookwire.ObserveEvent
	select {
	case ev = <-observed:
	case <-time.After(time.Second):
		t.Fatal("observer never received the event")
	}
	if ev.Kind != outboundhookwire.ObserveSent || ev.Channel != outboundhookwire.ChannelEmail ||
		ev.AccountHash != "hash-123" || ev.DocRef != "doc-456" {
		t.Errorf("unexpected event: %+v", ev)
	}
	if p.observeCount() != 1 {
		t.Errorf("observe count = %d, want 1", p.observeCount())
	}

	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("observer did not finish after release")
	}
}

func TestObserveIsBoundedByTimeout(t *testing.T) {
	slow := newCtxBlockProvider("slow-observe")
	d, _ := newDispatcher(t, outboundhook.WithObserveTimeout(40*time.Millisecond))
	d.Register(slow)

	start := time.Now()
	d.Observe(context.Background(), outboundhookwire.ObserveEvent{Kind: outboundhookwire.ObserveSent})
	select {
	case <-slow.finished:
	case <-time.After(2 * time.Second):
		t.Fatal("bounded observer did not return")
	}
	elapsed := time.Since(start)
	if elapsed > time.Second {
		t.Fatalf("observe took %v despite the 40ms budget", elapsed)
	}
}

func TestObservePanicDoesNotStopOtherObservers(t *testing.T) {
	goodSeen := make(chan struct{}, 1)
	good := &scriptedProvider{
		id:          "good-obs",
		observeSeen: goodSeen,
	}
	d, logs := newDispatcher(t, outboundhook.WithObserveTimeout(time.Second))
	d.Register(&panicProvider{id: "panic-obs"})
	d.Register(good)

	d.Observe(context.Background(), outboundhookwire.ObserveEvent{Kind: outboundhookwire.ObserveDocWrite})

	select {
	case <-goodSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("healthy observer did not run after the panicking sibling")
	}

	logs.waitFor(t, "observe panicked")
	if !logs.contains("panic-obs") {
		t.Errorf("expected the panic log to name the observer, got %v", logs.lines)
	}
}

// TestFaultLogsAreSanitized is the P2 regression: an untrusted provider's
// error text and panic value may embed outbound content. Every Prepare (enforce
// path) and Observe fault line must carry the provider id and a bounded type
// classification, and none may contain the raw sentinel text.
func TestFaultLogsAreSanitized(t *testing.T) {
	d, logs := newDispatcher(t)
	d.Register(&secretFaultProvider{id: "secret-error"})
	d.Register(&secretFaultProvider{id: "secret-panic"})

	// The enforced Prepare path logs synchronously.
	if results := d.Prepare(context.Background(), sampleRequest()); len(results) != 0 {
		t.Fatalf("both secret providers must fail open, got %+v", results)
	}

	// Observe is asynchronous; wait for both classifications.
	d.Observe(context.Background(), outboundhookwire.ObserveEvent{Kind: outboundhookwire.ObserveSent})
	logs.waitFor(t, "observe failed")
	logs.waitFor(t, "observe panicked")

	wantClasses := map[string]bool{
		`provider "secret-error" prepare failed: error(*errors.errorString)`: true,
		`provider "secret-panic" prepare panicked: panic(string)`:            true,
		`provider "secret-error" observe failed: error(*errors.errorString)`: true,
		`provider "secret-panic" observe panicked: panic(string)`:            true,
	}
	for line := range wantClasses {
		if !logs.contains(line) {
			t.Errorf("expected sanitized log line containing %q, got %v", line, logs.snapshot())
		}
	}
	for _, line := range logs.snapshot() {
		if strings.Contains(line, secretOutboundSentinel) {
			t.Fatalf("raw untrusted fault text leaked into the log: %q", line)
		}
	}
}

func TestObserveWithNoProvidersIsNoop(t *testing.T) {
	d := outboundhook.NewDispatcher()
	d.Observe(context.Background(), outboundhookwire.ObserveEvent{Kind: outboundhookwire.ObserveSent})
}

// ---- helpers ----------------------------------------------------------------

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
