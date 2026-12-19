package roundread

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDoSharesValueAndErrorWithinRound(t *testing.T) {
	ctx := With(t.Context())
	var calls atomic.Int32
	fetch := func() (map[string]int, error) {
		calls.Add(1)
		return map[string]int{"a": 1}, nil
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := Do(ctx, "queue", fetch)
			if err != nil || got["a"] != 1 {
				t.Errorf("Do = %v, %v", got, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("fetch called %d times, want 1", calls.Load())
	}
	if _, err := Do(ctx, "other", func() (int, error) { return 0, errors.New("failed") }); err == nil {
		t.Fatal("the other key did not return its error")
	}
}

func TestDoWithoutRoundDoesNotCache(t *testing.T) {
	ctx := t.Context()
	var calls int
	for range 2 {
		if _, err := Do(ctx, "queue", func() (int, error) { calls++; return calls, nil }); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 without a round", calls)
	}
}
