package outboundhook_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// blockingIsError is a provider-controlled error whose Is method blocks until
// the test releases it. errors.Is invokes Is/Unwrap on the error, so classifying
// the fault on the caller goroutine would escape the worker timeout.
type blockingIsError struct {
	entered    chan struct{}
	release    chan struct{}
	returned   chan struct{}
	enterOnce  sync.Once
	returnOnce sync.Once
}

func newBlockingIsError() *blockingIsError {
	return &blockingIsError{
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
		returned: make(chan struct{}),
	}
}

func (e *blockingIsError) Error() string { return "blocking-is-error" }

func (e *blockingIsError) Is(target error) bool {
	e.enterOnce.Do(func() { close(e.entered) })
	<-e.release
	e.returnOnce.Do(func() { close(e.returned) })
	return false
}

// releaseAndWait unblocks the stuck Is and waits until it has returned so the
// abandoned worker unwinds before the race detector inspects the test.
func (e *blockingIsError) releaseAndWait(t *testing.T) {
	t.Helper()
	close(e.release)
	select {
	case <-e.returned:
	case <-time.After(2 * time.Second):
		t.Fatal("provider Is did not return after release")
	}
}

// panickingIsError makes errors.Is panic through the provider-controlled Is.
type panickingIsError struct{}

func (panickingIsError) Error() string { return "panicking-is-error" }
func (panickingIsError) Is(error) bool {
	panic("provider Is panic")
}

type customFaultProvider struct {
	id  string
	err error
}

func (p *customFaultProvider) ID() string { return p.id }

func (p *customFaultProvider) Prepare(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	return outboundhookwire.PrepareResult{}, p.err
}

func (p *customFaultProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	return nil
}

// TestPrepareFaultClassificationStaysInWorker is the P1 regression for #34600.
// faultClass calls errors.Is, which runs provider-controlled Is/Unwrap code.
// That classification must happen inside the bounded worker so a blocking or
// panicking classifier cannot hold or crash the caller goroutine.
func TestPrepareFaultClassificationStaysInWorker(t *testing.T) {
	t.Run("blocking Is fails open within budget", func(t *testing.T) {
		faultErr := newBlockingIsError()
		d, _ := newDispatcher(t, outboundhook.WithEnforceTimeout(40*time.Millisecond))
		d.Register(&customFaultProvider{id: "blocking-is", err: faultErr})

		// Run on a goroutine so a regression (classification back on the
		// caller goroutine) fails the bounded wait instead of hanging the suite.
		done := make(chan []outboundhookwire.PrepareResult, 1)
		start := time.Now()
		go func() {
			done <- d.Prepare(context.Background(), sampleRequest())
		}()

		var results []outboundhookwire.PrepareResult
		select {
		case results = <-done:
		case <-time.After(time.Second):
			t.Fatal("Prepare blocked past its budget because a provider-controlled Is() blocked classification on the caller goroutine")
		}
		elapsed := time.Since(start)

		if len(results) != 0 {
			t.Fatalf("expected fail-open empty results, got %+v", results)
		}
		if elapsed > time.Second {
			t.Fatalf("Prepare took %v; provider-controlled Is escaped the worker budget", elapsed)
		}

		// Confirm the worker actually entered the classifier before releasing it.
		select {
		case <-faultErr.entered:
		case <-time.After(time.Second):
			t.Fatal("provider Is was never invoked by the worker")
		}
		faultErr.releaseAndWait(t)
	})

	t.Run("panicking Is is recovered in the worker", func(t *testing.T) {
		d, logs := newDispatcher(t, outboundhook.WithEnforceTimeout(time.Second))
		d.Register(&customFaultProvider{id: "panicking-is", err: panickingIsError{}})

		// A panic escaping callPrepare on the caller goroutine would fail this
		// test outright; the worker recovery must turn it into a fail-open skip.
		results := d.Prepare(context.Background(), sampleRequest())
		if len(results) != 0 {
			t.Fatalf("expected fail-open empty results, got %+v", results)
		}
		if !logs.contains("prepare panicked") || !logs.contains("panicking-is") {
			t.Fatalf("expected the worker recover to log the panic and cached id, got %v", logs.snapshot())
		}
		for _, line := range logs.snapshot() {
			if strings.Contains(line, "provider Is panic") {
				t.Fatalf("raw provider panic text must not reach the log: %q", line)
			}
		}
	})
}
