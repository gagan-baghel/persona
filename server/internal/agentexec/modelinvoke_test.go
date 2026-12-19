package agentexec_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
)

func TestLookupModelInvokerMissIsTypedAndFailsClosed(t *testing.T) {
	registry := agentexec.Registry{}

	cases := []struct {
		name string
		r    *agentexec.Registry
		key  agentexec.AdapterKey
	}{
		{name: "nil registry", r: nil, key: agentexec.AdapterKey{Family: agentexec.FamilyClaude, Protocol: agentexec.ProtocolHeadlessCLI}},
		{name: "unknown family", r: &registry, key: agentexec.AdapterKey{Family: "omp", Protocol: agentexec.ProtocolHeadlessCLI}},
		{name: "unknown protocol", r: &registry, key: agentexec.AdapterKey{Family: agentexec.FamilyClaude, Protocol: "terminal"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := agentexec.LookupModelInvoker(tc.r, tc.key)
			if got != nil {
				t.Fatalf("lookup returned %v for a miss, want nil invoker", got)
			}
			if !errors.Is(err, agentexec.ErrModelInvokerNotFound) {
				t.Fatalf("err = %v, want errors.Is ErrModelInvokerNotFound", err)
			}
			var notFound *agentexec.ModelInvokerNotFoundError
			if !errors.As(err, &notFound) {
				t.Fatalf("err = %T, want *ModelInvokerNotFoundError", err)
			}
			if notFound.Key != tc.key {
				t.Fatalf("not-found key = %+v, want %+v", notFound.Key, tc.key)
			}
		})
	}
}

func TestLookupModelInvokerHitResolvesRegisteredAdapter(t *testing.T) {
	var r agentexec.Registry
	key := agentexec.AdapterKey{Family: agentexec.FamilyAgy, Protocol: agentexec.ProtocolHeadlessCLI}
	if err := r.ModelInvokers.Register(key, invoker{}); err != nil {
		t.Fatal(err)
	}
	got, err := agentexec.LookupModelInvoker(&r, key)
	if err != nil {
		t.Fatalf("lookup hit failed: %v", err)
	}
	answer, err := got.Invoke(context.Background(), agentexec.ModelInvokeRequest{})
	if err != nil || answer.Text != "" {
		t.Fatalf("invoke = %+v, %v", answer, err)
	}
}

func TestLookupModelInvokerConcurrentReadsAreRaceFree(t *testing.T) {
	var r agentexec.Registry
	key := agentexec.AdapterKey{Family: agentexec.FamilyCodex, Protocol: agentexec.ProtocolHeadlessCLI}
	if err := r.ModelInvokers.Register(key, invoker{}); err != nil {
		t.Fatal(err)
	}
	const goroutines = 32
	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				got, err := agentexec.LookupModelInvoker(&r, key)
				if err != nil {
					errs <- err
					return
				}
				if _, err := got.Invoke(context.Background(), agentexec.ModelInvokeRequest{}); err != nil {
					// The shared fake accepts any request; a non-nil error here is a real fault.
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent lookup/invoke: %v", err)
	}
}

func TestModelInvokerNotFoundErrorWrapsSentinel(t *testing.T) {
	err := &agentexec.ModelInvokerNotFoundError{Key: agentexec.AdapterKey{Family: "x", Protocol: "y"}}
	if !errors.Is(err, agentexec.ErrModelInvokerNotFound) {
		t.Fatal("typed error does not wrap the sentinel")
	}
	got := err.Error()
	if got == "" {
		t.Fatal("empty error text")
	}
	if want := fmt.Sprintf("%s: %q/%q", agentexec.ErrModelInvokerNotFound, "x", "y"); got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
}
