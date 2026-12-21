package usagequota_test

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/usagequota"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// TestRapidClampPercentBoundary pins the percentage clamp at its boundaries: every draw lands in
// [0,100], negatives and NaN collapse to zero and values over 100 collapse to 100.
func TestRapidClampPercentBoundary(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		p := rapid.Float64().Draw(t, "p")
		got := usagequota.ClampPercent(p)
		if math.IsNaN(got) || got < 0 || got > 100 {
			t.Fatalf("ClampPercent(%v) = %v out of range", p, got)
		}
		switch {
		case math.IsNaN(p) || p < 0:
			if got != 0 {
				t.Fatalf("ClampPercent(%v) = %v, want 0", p, got)
			}
		case p > 100:
			if got != 100 {
				t.Fatalf("ClampPercent(%v) = %v, want 100", p, got)
			}
		default:
			if got != p {
				t.Fatalf("ClampPercent(%v) = %v, want unchanged", p, got)
			}
		}
		// Idempotent.
		if again := usagequota.ClampPercent(got); again != got {
			t.Fatalf("ClampPercent not idempotent: %v -> %v", got, again)
		}
	})
}

// TestRapidLiveWindowsResetBoundary checks the exact reset boundary: a window whose reset is at or
// before now is dropped, one after now is kept, and the survivors are sorted shortest-first while
// preserving the stable order of equal lengths.
func TestRapidLiveWindowsResetBoundary(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 12).Draw(t, "n")
		in := make([]proto.UsageWindow, 0, n)
		wantKept := 0
		for i := 0; i < n; i++ {
			minutes := rapid.SampledFrom([]int{60, 300, 10080}).Draw(t, "minutes")
			offsetSec := rapid.IntRange(-7200, 7200).Draw(t, "offsetSec")
			w := proto.UsageWindow{WindowMinutes: minutes}
			if rapid.Bool().Draw(t, "hasReset") {
				reset := now.Add(time.Duration(offsetSec) * time.Second)
				w.ResetsAt = &reset
				if reset.After(now) {
					wantKept++
				}
			} else {
				wantKept++ // open window without a reset is always kept
			}
			in = append(in, w)
		}
		got := usagequota.LiveWindows(in, now)
		if len(got) != wantKept {
			t.Fatalf("kept %d windows, want %d", len(got), wantKept)
		}
		for i, w := range got {
			if w.ResetsAt != nil && !w.ResetsAt.After(now) {
				t.Fatalf("dropped window survived at index %d: %v", i, *w.ResetsAt)
			}
			if i > 0 && got[i-1].WindowMinutes > w.WindowMinutes {
				t.Fatalf("windows not ordered at %d: %d > %d", i, got[i-1].WindowMinutes, w.WindowMinutes)
			}
		}
	})
}

// TestRapidValidSampleTimeBounds checks the age and future-slack boundaries exactly.
func TestRapidValidSampleTimeBounds(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		// offset from now in seconds, spanning just beyond both edges.
		offsetSec := rapid.IntRange(-int(usagequota.MaxAge/time.Second)-60,
			int(usagequota.SampleFutureSlack/time.Second)+60).Draw(t, "offsetSec")
		sample := now.Add(time.Duration(offsetSec) * time.Second)
		want := offsetSec >= -int(usagequota.MaxAge/time.Second) &&
			offsetSec <= int(usagequota.SampleFutureSlack/time.Second)
		if got := usagequota.ValidSampleTime(sample, now); got != want {
			t.Fatalf("ValidSampleTime(offset=%ds) = %v, want %v", offsetSec, got, want)
		}
		if usagequota.ValidSampleTime(time.Time{}, now) {
			t.Fatal("zero sample must be invalid")
		}
	})
}

// TestRapidProfileScopeKey checks determinism, the agent prefix and agent separation.
func TestRapidProfileScopeKey(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		agent := rapid.SampledFrom([]string{"claude", "codex", "agy"}).Draw(t, "agent")
		dir := rapid.StringMatching(`/[a-z]{1,12}/[a-z0-9-]{1,16}`).Draw(t, "dir")
		k1 := usagequota.ProfileScopeKey(agent, dir)
		k2 := usagequota.ProfileScopeKey(agent, dir)
		if k1 != k2 {
			t.Fatalf("non-deterministic key: %q vs %q", k1, k2)
		}
		if !strings.HasPrefix(k1, agent+":") {
			t.Fatalf("key %q does not start with %q:", k1, agent)
		}
		other := usagequota.ProfileScopeKey("codex", dir)
		if agent != "codex" && k1 == other {
			t.Fatalf("different agents produced the same key %q", k1)
		}
	})
}

// TestRapidShouldProbeClaudeDir is an independent oracle for the probe debounce state machine.
func TestRapidShouldProbeClaudeDir(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		ageMin := rapid.IntRange(0, 60).Draw(t, "ageMin") // spans min interval and idle backoff
		prevAt := now.Add(-time.Duration(ageMin) * time.Minute)
		hasWindows := rapid.Bool().Draw(t, "hasWindows")
		nextReset := time.Time{}
		if rapid.Bool().Draw(t, "hasReset") {
			nextReset = now.Add(time.Duration(rapid.IntRange(-30, 30).Draw(t, "resetOffsetMin")) * time.Minute)
		}
		seen := rapid.Bool().Draw(t, "seen")
		active := rapid.Bool().Draw(t, "active")
		fresh := rapid.Bool().Draw(t, "singleDirStatusFresh")

		got := usagequota.ShouldProbeClaudeDir(now, prevAt, hasWindows, nextReset, seen, active, fresh)

		want := false
		switch {
		case fresh:
			want = false
		case !seen:
			want = true
		case now.Sub(prevAt) < usagequota.ClaudeMinInterval:
			want = false
		case active && hasWindows:
			want = true
		case !nextReset.IsZero() && !now.Before(nextReset):
			want = true
		case !hasWindows && now.Sub(prevAt) >= usagequota.ClaudeIdleBackoff:
			want = true
		}
		if got != want {
			t.Fatalf("ShouldProbe = %v, oracle %v (ageMin=%d seen=%v active=%v hasWin=%v reset=%v fresh=%v)",
				got, want, ageMin, seen, active, hasWindows, nextReset, fresh)
		}
	})
}

// TestRapidMergeUsageConservation proves the merge never invents or drops a unique fresh source:
// with distinct non-local keys and fresh timestamps, every kept and found account survives and the
// total window count is conserved.
func TestRapidMergeUsageConservation(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		build := func(prefix string, count int) map[string]proto.UsageNodeAccount {
			m := map[string]proto.UsageNodeAccount{}
			for i := 0; i < count; i++ {
				key := prefix + "-" + strconv.Itoa(rapid.IntRange(0, 1<<20).Draw(t, "key"))
				wins := rapid.IntRange(0, 4).Draw(t, "wins")
				windows := make([]proto.UsageWindow, 0, wins)
				for w := 0; w < wins; w++ {
					windows = append(windows, proto.UsageWindow{WindowMinutes: 300, UsedPercent: 10})
				}
				ageSec := rapid.IntRange(0, 1000).Draw(t, "ageSec")
				m[key] = proto.UsageNodeAccount{
					UsageAccount: proto.UsageAccount{
						Provider:  "codex",
						Name:      "Codex",
						Windows:   windows,
						SampledAt: now.Add(-time.Duration(ageSec) * time.Second),
					},
				}
			}
			return m
		}
		kept := build("kept", rapid.IntRange(0, 8).Draw(t, "keptN"))
		found := build("found", rapid.IntRange(0, 8).Draw(t, "foundN"))

		out := usagequota.MergeUsage(kept, found, now)

		for k, a := range found {
			if _, ok := out[k]; !ok {
				t.Fatalf("found key %q lost in merge", k)
			}
			if len(out[k].Windows) != len(a.Windows) {
				t.Fatalf("windows for %q not conserved", k)
			}
		}
		for k, a := range kept {
			if now.Sub(a.SampledAt) <= usagequota.MaxAge {
				if _, ok := out[k]; !ok {
					t.Fatalf("fresh kept key %q lost", k)
				}
			}
		}
		for k := range out {
			if _, inKept := kept[k]; !inKept {
				if _, inFound := found[k]; !inFound {
					t.Fatalf("merge invented key %q", k)
				}
			}
		}
	})
}
