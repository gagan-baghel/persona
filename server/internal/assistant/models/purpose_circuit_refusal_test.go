package models

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
)

// The circuit tests in this file use synthetic errors and in-memory books only: no provider, network or database is
// involved.

func TestPurposeCircuitRefusedNotCountedInNormalPath(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	book := PurposeHealthBook{Now: func() time.Time { return now }}
	key := PurposeHealthKey{Purpose: "kb.project", Provider: "synthetic-provider", Model: "synthetic-refusal-normal"}

	if purposeCircuitExcluded(nil) {
		t.Fatal("nil error must not be excluded")
	}
	if purposeCircuitExcluded(errors.New("synthetic upstream 503")) {
		t.Fatal("a real upstream error must not be excluded")
	}
	if !purposeCircuitExcluded(context.Canceled) {
		t.Fatal("context.Canceled must stay excluded")
	}
	if !purposeCircuitExcluded(ai.ErrImageInputUnsupported) {
		t.Fatal("unsupported image input must stay excluded")
	}
	for _, err := range []error{
		ai.ErrRefused,
		&ai.RefusalError{StopReason: "refusal"},
		fmt.Errorf("synthetic refusal wrapper: %w", ai.ErrRefused),
	} {
		if !purposeCircuitExcluded(err) {
			t.Fatalf("purposeCircuitExcluded(%v) = false, want true", err)
		}
	}
	for _, err := range []error{
		context.DeadlineExceeded,
		ai.ErrTruncated,
		ai.ErrNoObject,
		ai.ErrUnterminated,
	} {
		if purposeCircuitExcluded(err) {
			t.Fatalf("purposeCircuitExcluded(%v) = true, want false", err)
		}
	}

	// More than enough refusals to trip the circuit if any were counted. Use the structured refusal the client
	// actually returns, the bare sentinel and a wrapped sentinel.
	refusals := []error{
		&ai.RefusalError{StopReason: "refusal"},
		ai.ErrRefused,
		fmt.Errorf("synthetic refusal wrapper: %w", ai.ErrRefused),
	}
	for i := range 15 {
		book.Record(key, refusals[i%len(refusals)], false, 0, false, nil)
	}
	if len(book.Entries) != 0 {
		t.Fatalf("refusals created health entries: %+v", book.Entries)
	}
	if book.IsTripped(key) {
		t.Fatal("model refusal tripped the circuit in the normal path")
	}
	if snaps := book.Snapshots(key.Purpose); len(snaps) != 0 {
		t.Fatalf("refusals were recorded as samples: %+v", snaps)
	}
}

func TestPurposeCircuitRealErrorsStillCount(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	book := PurposeHealthBook{Now: func() time.Time { return now }}
	key := PurposeHealthKey{Purpose: "kb.compress", Provider: "synthetic-provider", Model: "synthetic-real-error"}

	for range 7 {
		book.Record(key, nil, false, 0, false, nil)
	}
	for range 3 {
		book.Record(key, errors.New("synthetic upstream 503"), false, 0, false, nil)
	}

	entry := book.Entries[key]
	if entry == nil {
		t.Fatal("real errors created no health entry")
	}
	if entry.totalCalls != 10 || entry.totalFailures != 3 {
		t.Fatalf("totals = %d calls / %d failures, want 10 / 3", entry.totalCalls, entry.totalFailures)
	}
	if entry.count != 10 || entry.failures != 3 {
		t.Fatalf("window = %d calls / %d failures, want 10 / 3", entry.count, entry.failures)
	}
	if entry.TripCount != 1 || !book.IsTripped(key) {
		t.Fatalf("real errors did not trip: trip count=%d tripped=%v", entry.TripCount, book.IsTripped(key))
	}
}

func TestPurposeCircuitRefusalExcludedInEveryMode(t *testing.T) {
	modes := []struct {
		name     string
		isProbe  bool
		degraded bool
	}{
		{name: "normal"},
		{name: "half_open_probe", isProbe: true},
		{name: "degraded_passthrough", degraded: true},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
			book := PurposeHealthBook{Now: func() time.Time { return now }}
			key := PurposeHealthKey{Purpose: "agent.title", Provider: "synthetic-provider", Model: "synthetic-mode-" + mode.name}
			tripCircuitForRefusalTest(t, &book, key)

			entry := book.Entries[key]
			beforeCalls := entry.totalCalls
			beforeFailures := entry.totalFailures
			beforeWindowCalls := entry.count
			beforeWindowFailures := entry.failures
			beforeTrips := entry.TripCount
			beforeOpenUntil := entry.OpenUntil

			probeToken := uint64(0)
			if mode.isProbe {
				now = now.Add(PurposeCircuitCooldown)
				route, token := book.Acquire(key)
				if route != PurposeRouteProbe || token == 0 {
					t.Fatalf("after cooldown acquire = (%v, %d), want probe with a token", route, token)
				}
				probeToken = token
			}

			book.Record(key, fmt.Errorf("synthetic %s refusal: %w", mode.name, ai.ErrRefused),
				mode.isProbe, probeToken, mode.degraded, nil)

			entry = book.Entries[key]
			if entry.totalCalls != beforeCalls || entry.totalFailures != beforeFailures {
				t.Fatalf("totals changed to %d/%d, want %d/%d",
					entry.totalCalls, entry.totalFailures, beforeCalls, beforeFailures)
			}
			if entry.count != beforeWindowCalls || entry.failures != beforeWindowFailures {
				t.Fatalf("window changed to %d/%d, want %d/%d",
					entry.count, entry.failures, beforeWindowCalls, beforeWindowFailures)
			}
			if entry.TripCount != beforeTrips {
				t.Fatalf("trip count = %d, want %d", entry.TripCount, beforeTrips)
			}
			if !entry.OpenUntil.Equal(beforeOpenUntil) {
				t.Fatalf("open until changed from %s to %s", beforeOpenUntil, entry.OpenUntil)
			}
			if mode.isProbe && entry.Probing {
				t.Fatal("the refused probe did not release its probe slot")
			}
		})
	}
}

func TestPurposeCircuitHalfOpenRefusalDoesNotReopen(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	book := PurposeHealthBook{Now: func() time.Time { return now }}
	key := PurposeHealthKey{Purpose: "kb.project", Provider: "synthetic-provider", Model: "synthetic-half-open-refusal"}
	tripCircuitForRefusalTest(t, &book, key)

	entry := book.Entries[key]
	beforeCalls := entry.totalCalls
	beforeFailures := entry.totalFailures
	beforeTrips := entry.TripCount
	originalOpenUntil := entry.OpenUntil

	now = now.Add(PurposeCircuitCooldown)
	route, firstToken := book.Acquire(key)
	if route != PurposeRouteProbe || firstToken == 0 {
		t.Fatalf("first half-open acquire = (%v, %d), want probe", route, firstToken)
	}
	book.Record(key, fmt.Errorf("synthetic probe refusal: %w", ai.ErrRefused), true, firstToken, false, nil)

	entry = book.Entries[key]
	if entry.totalCalls != beforeCalls || entry.totalFailures != beforeFailures {
		t.Fatalf("refused probe changed totals to %d/%d, want %d/%d",
			entry.totalCalls, entry.totalFailures, beforeCalls, beforeFailures)
	}
	if entry.TripCount != beforeTrips {
		t.Fatalf("refused probe raised trip count to %d, want %d", entry.TripCount, beforeTrips)
	}
	if !entry.OpenUntil.Equal(originalOpenUntil) {
		t.Fatalf("refused probe extended cooldown: open until %s, want %s", entry.OpenUntil, originalOpenUntil)
	}
	if entry.Probing {
		t.Fatal("refused probe left Probing=true")
	}

	// The released probe slot admits a fresh generation. A late refusal carrying the old token must not release it.
	route, secondToken := book.Acquire(key)
	if route != PurposeRouteProbe || secondToken <= firstToken {
		t.Fatalf("second acquire = (%v, %d), want probe token > %d", route, secondToken, firstToken)
	}
	book.Record(key, ai.ErrRefused, true, firstToken, false, nil)
	if route, _ := book.Acquire(key); route != purposeRouteFallback {
		t.Fatalf("stale refusal released the newer probe: acquire = %v, want fallback", route)
	}
	book.Record(key, ai.ErrRefused, true, secondToken, false, nil)

	// A real failure on the next probe still counts and re-opens the circuit for a fresh cooldown.
	route, thirdToken := book.Acquire(key)
	if route != PurposeRouteProbe || thirdToken <= secondToken {
		t.Fatalf("third acquire = (%v, %d), want probe token > %d", route, thirdToken, secondToken)
	}
	book.Record(key, errors.New("synthetic probe upstream 503"), true, thirdToken, false, nil)

	entry = book.Entries[key]
	if entry.TripCount != beforeTrips+1 {
		t.Fatalf("real failed probe trip count = %d, want %d", entry.TripCount, beforeTrips+1)
	}
	if entry.totalCalls != beforeCalls+1 || entry.totalFailures != beforeFailures+1 {
		t.Fatalf("real failed probe totals = %d/%d, want %d/%d",
			entry.totalCalls, entry.totalFailures, beforeCalls+1, beforeFailures+1)
	}
	wantOpenUntil := now.Add(book.openDuration())
	if !entry.OpenUntil.Equal(wantOpenUntil) {
		t.Fatalf("real failed probe open until = %s, want %s", entry.OpenUntil, wantOpenUntil)
	}
}

func tripCircuitForRefusalTest(t *testing.T, book *PurposeHealthBook, key PurposeHealthKey) {
	t.Helper()
	for range PurposeCircuitMinSamples {
		book.Record(key, errors.New("synthetic upstream unavailable"), false, 0, false, nil)
	}
	entry := book.Entries[key]
	if entry == nil || entry.TripCount != 1 {
		t.Fatalf("circuit setup: entry=%+v, want exactly one trip", entry)
	}
}
