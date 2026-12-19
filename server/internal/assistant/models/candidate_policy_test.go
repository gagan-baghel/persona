package models

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestOrderedScoreKeepsDeclaredOrder(t *testing.T) {
	known := func(h float64) candidateHeadroom {
		return candidateHeadroom{Known: true, H: h, Percent: h * 100}
	}
	slow := CandidateStats{N: 10, MinutesP50: 30, FirstPass: 0.5}
	fast := CandidateStats{N: 10, MinutesP50: 10, FirstPass: 1}
	in := []ScoreInput{
		{Index: 0, Launcher: "claude", Model: "m0", Usable: true, Headroom: known(0.35), Stats: slow},
		{Index: 1, Launcher: "codex", Model: "m1", Usable: true, Stats: fast},
	}
	if got := ScoreCandidates(in, CandidateStats{}, CandidatePolicyPace); got.Index != 1 {
		t.Fatalf("pace chose %d, want the better score at 1: %+v", got.Index, got.Scores)
	}
	got := ScoreCandidates(in, CandidateStats{}, CandidatePolicyOrdered)
	if got.Index != 0 || got.Reason != DispatchFirst {
		t.Fatalf("ordered chose %d (%s), want candidate 0 first: %+v", got.Index, got.Reason, got.Scores)
	}

	in[0].Headroom = known(0)
	if got := ScoreCandidates(in, CandidateStats{}, CandidatePolicyOrdered); got.Index != 1 || got.Reason != DispatchQuota {
		t.Fatalf("reserve exhaustion chose %d (%s), want 1 (quota): %+v", got.Index, got.Reason, got.Scores)
	}
	in[0].Usable = false
	if got := ScoreCandidates(in, CandidateStats{}, CandidatePolicyOrdered); got.Index != 1 || got.Reason != DispatchUnavailable {
		t.Fatalf("unavailable candidate chose %d (%s), want 1 (unavailable): %+v", got.Index, got.Reason, got.Scores)
	}
	in[0].Usable, in[0].Headroom = true, candidateHeadroom{}
	if got := ScoreCandidates(in, CandidateStats{}, CandidatePolicyOrdered); got.Index != 0 || got.Reason != DispatchFirst {
		t.Fatalf("unknown quota excluded candidate 0: %d (%s): %+v", got.Index, got.Reason, got.Scores)
	}
	in[0].Headroom, in[1].Headroom = known(0), known(0)
	if got := ScoreCandidates(in, CandidateStats{}, CandidatePolicyOrdered); got.Index != 0 || got.Reason != DispatchOverPace {
		t.Fatalf("all candidates exhausted chose %d (%s), want the first usable over pace: %+v", got.Index, got.Reason, got.Scores)
	}
}

func TestCandidatePolicyCanonicalAndSerialized(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "", true},
		{"pace", "", true},
		{" pace ", "", true},
		{"ordered", CandidatePolicyOrdered, true},
		{" ordered ", CandidatePolicyOrdered, true},
		{"fastest", "", false},
	} {
		got, ok := assistantwire.CanonicalCandidatePolicy(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("CanonicalCandidatePolicy(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
	raw, err := json.Marshal(ModelTier{Launcher: "claude"})
	if err != nil || strings.Contains(string(raw), "candidate_policy") {
		t.Fatalf("default tier serialization changed: %s (%v)", raw, err)
	}
	raw, err = json.Marshal(policyTier(CandidatePolicyOrdered))
	if err != nil || !strings.Contains(string(raw), `"candidate_policy":"ordered"`) {
		t.Fatalf("ordered tier serialization: %s (%v)", raw, err)
	}
	pace := policyTier(CandidatePolicyPace)
	pace.Normalize()
	if pace.CandidatePolicy != "" {
		t.Fatalf("pace was not canonicalized to the default: %+v", pace)
	}
}

func TestOrderedHeadroomUsesRemainingReserveNotLinearPace(t *testing.T) {
	now := time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)
	account := proto.UsageAccount{
		ID: "a", Provider: "claude", SampledAt: now,
		Windows: []proto.UsageWindow{
			paceAt(now, "5h", 300, time.Hour, 5, ""),
			paceAt(now, "7d", 10080, 4*24*time.Hour, 55, ""),
		},
	}
	pace := headroomOfFor([]proto.UsageAccount{account}, "claude", "", now, CandidatePolicyPace)
	if !pace.Known || pace.H != 0 || pace.RecoversAt == nil {
		t.Fatalf("pace headroom = %+v, want known zero with a recovery time", pace)
	}
	ordered := headroomOfFor([]proto.UsageAccount{account}, "claude", "", now, CandidatePolicyOrdered)
	if !ordered.Known || math.Abs(ordered.H-0.35) > 1e-9 || ordered.RecoversAt != nil {
		t.Fatalf("ordered headroom = %+v, want 35 points from the weekly reserve", ordered)
	}
}

func TestOrderedWindowReserveAndExhaustion(t *testing.T) {
	now := time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)
	reset := func(w proto.UsageWindow) time.Time { return *w.ResetsAt }
	for _, c := range []struct {
		name string
		w    proto.UsageWindow
		pp   float64
		ok   bool
	}{
		{name: "short below reserve", w: paceAt(now, "5h", 300, time.Hour, 80, ""), pp: 5, ok: true},
		{name: "short at reserve", w: paceAt(now, "5h", 300, time.Hour, 85, ""), ok: true},
		{name: "short exhausted", w: paceAt(now, "5h", 300, time.Hour, 95, ""), pp: -10, ok: true},
		{name: "weekly at reserve", w: paceAt(now, "7d", 10080, 4*24*time.Hour, 90, ""), ok: true},
		{name: "unused short without reset", w: proto.UsageWindow{Label: "5h", WindowMinutes: 300}, pp: 85, ok: true},
		{name: "unused weekly without reset", w: proto.UsageWindow{Label: "7d", WindowMinutes: 10080}, pp: 90, ok: true},
		{name: "used without reset stays unknown", w: proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			pp, at, ok := windowHeadroomFor(c.w, now, CandidatePolicyOrdered)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if !ok {
				return
			}
			if math.Abs(pp-c.pp) > 1e-9 {
				t.Fatalf("headroom = %v, want %v", pp, c.pp)
			}
			if c.w.ResetsAt == nil {
				if !at.Equal(now) {
					t.Fatalf("unused window recovery = %v, want now", at)
				}
			} else if pp <= 0 && !at.Equal(reset(c.w)) {
				t.Fatalf("exhausted window recovery = %v, want reset %v", at, reset(c.w))
			}
		})
	}
	stale := proto.UsageAccount{ID: "stale", Provider: "claude", Stale: true, Windows: []proto.UsageWindow{
		paceAt(now, "5h", 300, time.Hour, 0, ""),
	}}
	if got := headroomOfFor([]proto.UsageAccount{stale}, "claude", "", now, CandidatePolicyOrdered); got.Known || !got.Stale {
		t.Fatalf("stale ordered quota = %+v, want unknown and stale", got)
	}
}
