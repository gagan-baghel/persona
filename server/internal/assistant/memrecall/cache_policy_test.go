package memrecall

import (
	"testing"
	"time"
)

func TestRetryBackoffAndRefreshWindow(t *testing.T) {
	cases := []struct {
		failures int
		want     time.Duration
	}{
		{0, 10 * time.Second},
		{1, 10 * time.Second},
		{2, 20 * time.Second},
		{3, 30 * time.Second},
		{4, 30 * time.Second},
		{100, 30 * time.Second},
	}
	for _, tc := range cases {
		if got := RetryBackoff(tc.failures); got != tc.want {
			t.Errorf("RetryBackoff(%d) = %s, want %s", tc.failures, got, tc.want)
		}
		if got := CacheRefreshWindow(true, tc.failures); got != tc.want {
			t.Errorf("CacheRefreshWindow(true, %d) = %s, want %s", tc.failures, got, tc.want)
		}
	}
	if got := CacheRefreshWindow(false, 5); got != CacheFresh {
		t.Errorf("CacheRefreshWindow(false, 5) = %s, want %s", got, CacheFresh)
	}
}

func TestCacheStaleWindowBoundaries(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	if !CacheShouldKeepStale(true, true, t0, t0.Add(14*time.Minute+59*time.Second)) {
		t.Fatal("expected stale batch retained at 14m59s")
	}
	if !CacheShouldKeepStale(true, true, t0, t0.Add(15*time.Minute)) {
		t.Fatal("expected stale batch retained at exact 15m boundary")
	}
	if CacheShouldKeepStale(true, true, t0, t0.Add(15*time.Minute+time.Second)) {
		t.Fatal("expected stale batch dropped past 15m")
	}
	if CacheShouldKeepStale(false, true, t0, t0.Add(time.Minute)) {
		t.Fatal("generation change must never retain previous generation's stale batch")
	}
	if CacheShouldKeepStale(true, false, t0, t0.Add(time.Minute)) {
		t.Fatal("empty previous batch must not report keep-stale")
	}
	if CacheShouldKeepStale(true, true, time.Time{}, t0.Add(time.Minute)) {
		t.Fatal("zero goodAt must not keep stale batch")
	}

	if CacheStaleExpired(false, t0, t0.Add(20*time.Minute)) {
		t.Fatal("healthy cache must not expire as failed-stale")
	}
	if CacheStaleExpired(true, t0, t0.Add(15*time.Minute)) {
		t.Fatal("failed cache at exact 15m must not be expired yet")
	}
	if !CacheStaleExpired(true, t0, t0.Add(15*time.Minute+time.Second)) {
		t.Fatal("failed cache past 15m must expire")
	}
	if CacheStaleExpired(true, time.Time{}, t0.Add(20*time.Minute)) {
		t.Fatal("zero goodAt must not report stale expired")
	}
}
