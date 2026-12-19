package db

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestModelUsageBatcherCoalescesConcurrentCalls(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	call := ModelCall{Purpose: "triage", Route: "api", Provider: "p", Model: "m", InputTokens: 1}
	const callers = 8
	start := make(chan struct{})
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- d.AddModelCallBatched(ctx, now, call)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.ModelUsageByPurpose(ctx, now, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got["triage"].Calls != callers || got["triage"].InputTokens != callers {
		t.Fatalf("coalesced usage=%+v, want %d calls", got["triage"], callers)
	}
}

type fallbackModelCallWriter struct{ calls int }

func (w *fallbackModelCallWriter) AddModelCall(context.Context, time.Time, ModelCall) error {
	w.calls++
	return nil
}

func TestAddModelCallBatchedFallsBackToSingleCallStore(t *testing.T) {
	st := &fallbackModelCallWriter{}
	if err := AddModelCallBatched(context.Background(), st, time.Now(), ModelCall{}); err != nil {
		t.Fatal(err)
	}
	if st.calls != 1 {
		t.Fatalf("single-call writes=%d, want 1", st.calls)
	}
}

func TestModelUsageBatchMergesDuplicateKeys(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	base := ModelUsageDelta{At: now, Purpose: "triage", Route: "api", Provider: "p", Model: "m", Calls: 1,
		InputTokens: 10, OutputTokens: 2}
	other := base
	other.Purpose = "naming"
	other.Calls = 3
	other.Failures = 1
	rows := []ModelUsageDelta{base, other, base}
	stale := base
	stale.At = now.AddDate(0, 0, -ModelUsageKeep-1)
	stale.Purpose = "expired"
	rows = append(rows, stale)
	if err := d.AddModelUsage(ctx, rows); err != nil {
		t.Fatal(err)
	}
	var expired int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM model_usage WHERE purpose='expired'`).Scan(&expired); err != nil {
		t.Fatal(err)
	}
	if expired != 0 {
		t.Fatalf("inserted %d rows older than the retention cutoff", expired)
	}
	got, err := d.ModelUsageByPurpose(ctx, now, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got["triage"] != (ModelUsage{Calls: 2, InputTokens: 20, OutputTokens: 4}) {
		t.Fatalf("triage=%+v", got["triage"])
	}
	if got["naming"] != (ModelUsage{Calls: 3, Failures: 1, InputTokens: 10, OutputTokens: 2}) {
		t.Fatalf("naming=%+v", got["naming"])
	}
	if err := d.AddModelUsage(ctx, nil); err != nil {
		t.Fatalf("empty batch: %v", err)
	}
}
