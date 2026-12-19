package models

import (
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestBalancedPoolRoutingMatrix(t *testing.T) {
	pool := []TierCandidate{
		{Launcher: "fixture-claude", Model: "claude-fixture"},
		{Launcher: "agy-fixture", Model: "gemini-fixture"},
		{Launcher: "fixture-codex", Model: "gpt-6.3-fixture"},
	}
	// Usage is measured in percentage points. Half an hour into a five-hour
	// window the initial allowance stays at 17 points, independent of test speed.
	type usage [3]float64
	for _, tc := range []struct {
		name                string
		used                usage
		want                int
		reason              string
		rule                string
		rework, failures    int
		late, offline, core bool
	}{
		{name: "A Gemini wins", used: usage{100, 1, 12}, want: 1, reason: DispatchQuota},
		{name: "A Codex beats available Gemini", used: usage{100, 12, 1}, want: 2, reason: DispatchScore},
		{name: "B narrow gap preserves order", used: usage{3, 2, 2}, reason: DispatchFirst},
		{name: "B Gemini has room", used: usage{16, 1, 7}, want: 1, reason: DispatchScore},
		{name: "B Codex has room", used: usage{16, 7, 1}, want: 2, reason: DispatchScore},
		{name: "C healthy continuation", used: usage{16, 7, 1}, reason: DispatchKept},
		{name: "C long recovery", used: usage{60, 7, 1}, want: 2, reason: DispatchSwitched, rule: SwitchQuota},
		{name: "C short recovery below watermark", used: usage{89, 7, 1}, late: true, reason: DispatchKept},
		{name: "C watermark", used: usage{90, 7, 1}, late: true, want: 2, reason: DispatchSwitched, rule: SwitchQuota},
		{name: "C below streak limits", used: usage{16, 7, 1}, rework: 1, failures: 2, reason: DispatchKept},
		{name: "C rework", used: usage{16, 7, 1}, rework: 2, want: 2, reason: DispatchSwitched, rule: SwitchRework},
		{name: "C failed starts", used: usage{16, 1, 7}, failures: 3, want: 1, reason: DispatchSwitched, rule: SwitchFailing},
		{name: "D all over pace", used: usage{30, 25, 20}, reason: DispatchOverPace},
		{name: "D first unavailable", used: usage{30, 25, 20}, offline: true, want: 1, reason: DispatchOverPace},
		{name: "E ordered core", used: usage{16, 7, 1}, core: true, reason: DispatchFirst},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "dev"
			tier := ModelTier{Candidates: pool, Balanced: true}
			if tc.core {
				name = "core"
				tier.Balanced = false
				tier.CandidatePolicy = CandidatePolicyOrdered
			}
			s, f := pickerServiceL2(t, map[string]ModelTier{name: tier})
			f.launcherList = []proto.Launcher{{Name: pool[0].Launcher, Agent: "claude"}, {Name: pool[1].Launcher, Agent: "agy"}, {Name: pool[2].Launcher, Agent: "codex"}}
			if tc.offline {
				f.launcherList = f.launcherList[1:]
			}
			d := newFleetDevsT5()
			d.add("server", "server")
			f.setDevsT5(d)
			now := time.Now().UTC()
			for i, provider := range []string{"claude", "antigravity", "codex"} {
				elapsed := 30 * time.Minute
				if i == 0 && tc.late {
					elapsed = 4 * time.Hour
				}
				model := ""
				if i == 1 {
					model = "Gemini models"
				}
				d.accounts = append(d.accounts, proto.UsageAccount{ID: provider, Provider: provider, Local: true, Machines: []string{"server"}, SampledAt: now, Windows: []proto.UsageWindow{paceAt(now, "5h", 300, elapsed, tc.used[i], model)}})
			}
			facts := TierFacts{Machine: "server", TaskDispatch: true}
			if tc.reason == DispatchKept || tc.reason == DispatchSwitched {
				facts.Keep = &TierKeep{Prev: TaskDispatch{Tier: name, Launcher: pool[0].Launcher, Model: pool[0].Model, Failed: tc.failures}, Rework: tc.rework}
			}
			got, err := s.PickTierCandidate(t.Context(), name, facts)
			want := pool[tc.want]
			if err != nil || got.Balanced != tier.Balanced || got.Candidate != tc.want || got.Tier.Launcher != want.Launcher || got.Tier.Model != want.Model || got.Reason != tc.reason {
				t.Fatalf("want %s (%s), got %+v, err %v", want.Launcher, tc.reason, got, err)
			}
			if facts.Keep != nil {
				rule, _ := got.Args["rule"].(string)
				if rule != tc.rule {
					t.Fatalf("rule = %q, want %q", rule, tc.rule)
				}
				return
			}
			if tc.core {
				return
			}
			if len(got.Scores) != len(pool) {
				t.Fatalf("scores = %+v", got.Scores)
			}
			for i, line := range got.Scores {
				if tc.offline && i == 0 {
					if line.Skip != DispatchUnavailable {
						t.Fatalf("offline: %+v", line)
					}
					continue
				}
				h := math.Max(0, (17-tc.used[i])/100)
				if !line.Headroom.Known || math.Abs(line.Headroom.H-h) > 1e-9 {
					t.Fatalf("%s headroom = %+v, want %v", line.Launcher, line.Headroom, h)
				}
				if h == 0 {
					if line.Skip != DispatchQuota || line.Score != nil {
						t.Fatalf("quota: %+v", line)
					}
					continue
				}
				// Equal cold-start priors cost 45 minutes before the headroom penalty.
				score := math.Round(100*(45+30/(1+10*h))) / 100
				if line.Skip != "" || line.Score == nil || *line.Score != score {
					t.Fatalf("%s score = %+v, want %.2f", line.Launcher, line, score)
				}
			}
		})
	}
}
