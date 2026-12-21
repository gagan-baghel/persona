package models

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Four candidate-routing regressions (#17011), each on synthetic data, and a synthetic replay of fifteen dev
// dispatches.

// Defect 1: an rc-file or companion launcher names its agent; one named after an agent runs it.
func TestLauncherProviderReadsRcFileLaunchers(t *testing.T) {
	s, _ := routingRigL2(t)
	ctx := context.Background()
	putRcLaunchersL2(t, s, map[string][]proto.Launcher{
		"m1": {{Name: "agy", Source: "agy", Agent: "agy"}, {Name: "codex"}, {Name: "relay-claude"}},
		"m2": {{Name: "agy"}},
	})
	for _, c := range []struct{ machine, launcher, want string }{
		// its agent field
		{"m1", "agy", "agy"},
		// no agent field: named after the agent
		{"m2", "agy", "agy"},
		// the same for codex
		{"m1", "codex", "codex"},
		// names no agent: unknown, never guessed
		{"m1", "relay-claude", ""},
		// not listed
		{"m1", "missing", ""},
		// another machine's list is not this one's
		{"m3", "agy", ""},
	} {
		if got := s.LauncherProvider(ctx, c.machine, c.launcher); got != c.want {
			t.Errorf("%s/%s: %q, want %q", c.machine, c.launcher, got, c.want)
		}
	}
	// The health record still comes first.
	s.RecordHealth(ctx, "m1", "relay-claude", HealthResult{Agent: "claude", Ok: true, Source: HealthSourceCheck})
	if got := s.LauncherProvider(ctx, "m1", "relay-claude"); got != "claude" {
		t.Fatalf("health record: %q", got)
	}
}

// Defect 1 end to end: an rc-file agy launcher reads the antigravity account's windows.
func TestAgyCandidateReadsAntigravityHeadroom(t *testing.T) {
	s, d := routingRigL2(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 7, 35, 0, 0, time.UTC)
	putRcLaunchersL2(t, s, map[string][]proto.Launcher{"m1": {{Name: "agy", Source: "agy", Agent: "agy"}}})
	d.accounts = []proto.UsageAccount{antigravityAccount(now)}
	got := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "agy", "gemini", now)
	if !got.Known || math.Abs(got.Percent-gemini7dHeadroom) > 0.01 {
		t.Fatalf("agy/gemini headroom = %+v, want known %.2f%%", got, gemini7dHeadroom)
	}
	// 2: the Claude and GPT pool has not started its clock: the weekly window's start share binds.
	got = s.CandidateHeadroomAt(ctx, d.accounts, "m1", "agy", "claude", now)
	if !got.Known || math.Abs(got.H-0.9/7) > 1e-9 {
		t.Fatalf("agy/claude headroom = %+v, want known %.4f", got, 0.9/7)
	}
}

// A synthetic Antigravity reading: Gemini 5 h 33 % used with two hours left, 7 d 54 % used with two days left;
// the Claude and GPT pool unused, so it reports no reset time.
func antigravityAccount(now time.Time) proto.UsageAccount {
	return proto.UsageAccount{ID: "agy-1", Provider: "antigravity", SampledAt: now, Local: true, Windows: []proto.UsageWindow{
		paceAt(now, "5h", 300, 3*time.Hour, 33, "Gemini models"),
		paceAt(now, "7d", 10080, 5*24*time.Hour, 54, "Gemini models"),
		{Label: "5h", WindowMinutes: 300, Model: "Claude and GPT models"},
		{Label: "7d", WindowMinutes: 10080, Model: "Claude and GPT models"},
	}}
}

// gemini7dHeadroom is that reading's binding window, the weekly one: 5/7 × 90 − 54 points.
var gemini7dHeadroom = 5.0/7*90 - 54

// Defect 3: a launcher with no pool whose provider has no window reading is judged from the provider's capacity.
func TestHeadroomFallsBackToCapacity(t *testing.T) {
	s, d := routingRigL2(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 7, 35, 0, 0, time.UTC)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw-claude", Agent: "claude", BaseURL: "https://gw.example", Model: "m"}})
	// windows of another provider only
	d.accounts = []proto.UsageAccount{antigravityAccount(now)}
	d.capacity = proto.CapacitySnapshot{CheckedAt: now, Providers: []proto.ProviderCapacity{{Provider: "claude", Accounts: 3, Available: 2}}}
	got := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "claude-opus-5-5", now)
	if !got.Known || math.Abs(got.H-0.34) > 1e-9 {
		t.Fatalf("capacity headroom = %+v, want 0.34", got)
	}
	recovery := now.Add(time.Hour)
	d.capacity = saturatedT5("claude", recovery, false)
	got = s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "claude-opus-5-5", now)
	if !got.Known || got.H != 0 || got.RecoversAt == nil || !got.RecoversAt.Equal(recovery) {
		t.Fatalf("saturated provider = %+v", got)
	}
	d.capacity = saturatedT5("claude", recovery, true)
	if got := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "claude-opus-5-5", now); got.Known || !got.Stale {
		t.Fatalf("stale capacity = %+v", got)
	}
	d.capacity = proto.CapacitySnapshot{}
	if got := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "claude-opus-5-5", now); got.Known || got.Stale {
		t.Fatalf("nothing known = %+v", got)
	}
}

func TestCustomGatewayLauncherExcludesLocalSubscriptionHeadroom(t *testing.T) {
	s, d := routingRigL2(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 7, 35, 0, 0, time.UTC)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "gw-codex", Agent: "codex", BaseURL: "https://gw.example/v1", Model: "m-codex",
	}})
	reset := now.Add(3 * 24 * time.Hour)
	localCodex := proto.UsageAccount{
		ID:         "local-codex",
		Provider:   "codex",
		Local:      true,
		Origin:     "m1/source/codex-default",
		MachineIDs: []wireids.MachineID{"m1"},
		Machines:   []string{"m1"},
		SampledAt:  now,
		Windows: []proto.UsageWindow{
			{Label: "7d", WindowMinutes: 10080, UsedPercent: 95, ResetsAt: &reset},
		},
	}
	d.accounts = []proto.UsageAccount{localCodex}
	// Production CapacitySnapshot folds local subscription accounts into Providers; unmatched custom gateways
	// must NOT re-read that local subscription capacity either.
	d.capacity = saturatedT5("codex", reset, false)
	got := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-codex", "m-codex", now)
	if got.Known || got.Stale {
		t.Fatalf("custom-gateway launcher inherited local subscription headroom or capacity: %+v", got)
	}

	// Gateway-attributed accounts remain visible to unmatched custom gateways, while local-only rows stay excluded.
	gwCodex := proto.UsageAccount{
		ID:        "gw-pool-codex",
		Provider:  "codex",
		Sources:   []string{"gateway-usage"},
		SampledAt: now,
		Windows: []proto.UsageWindow{
			{Label: "7d", WindowMinutes: 10080, UsedPercent: 10, ResetsAt: &reset},
		},
	}
	gotWithGW := s.CandidateHeadroomAt(ctx, []proto.UsageAccount{localCodex, gwCodex}, "m1", "gw-codex", "m-codex", now)
	if !gotWithGW.Known || gotWithGW.H <= 0 {
		t.Fatalf("custom-gateway launcher failed to read gateway account headroom: %+v", gotWithGW)
	}
}

// trialDispatch is one synthetic dev dispatch: the machine, how many of the gateway candidate's accepted dev
// samples existed then, and that candidate's expected score (0: not checked).
type trialDispatch struct {
	machine  string
	samples  int
	recorded float64
}

// Fifteen synthetic dev dispatches, in order: three before any sample, then twelve as the samples came.
var trialDispatches = []trialDispatch{
	{"m1", 0, 0}, {"m1", 0, 0}, {"m1", 0, 0},
	{"m1", 1, 148.89}, {"m1", 1, 0}, {"m1", 2, 0}, {"m1", 3, 0}, {"m1", 4, 0},
	{"m2", 5, 126.43}, {"m1", 5, 0}, {"m2", 6, 145.73}, {"m1", 6, 0},
	{"m1", 7, 138.56}, {"m1", 7, 0}, {"m1", 8, 0},
}

// replayTrial scores the dev candidates (agy/gemini, gw-claude/claude-opus-5-5, agy/claude) for each dispatch
// with the headroom the manager reads now, and checks the gateway candidate's score against the expected one.
func replayTrial(t *testing.T, s *Component, d *fleetDevsT5, now time.Time) []CandidateChoice {
	t.Helper()
	list := []struct{ launcher, model string }{{"agy", "gemini"}, {"gw-claude", "claude-opus-5-5"}, {"agy", "claude"}}
	var out []CandidateChoice
	for i, dispatch := range trialDispatches {
		stats := trialStats(dispatch.samples)
		in := make([]ScoreInput, len(list))
		for j, c := range list {
			in[j] = ScoreInput{Index: j, Launcher: c.launcher, Model: c.model, Usable: true,
				Headroom: s.CandidateHeadroomAt(context.Background(), d.accounts, dispatch.machine, c.launcher, c.model, now),
				Stats:    stats.By[CandidateStatsKey{Launcher: c.launcher, Model: c.model}]}
		}
		got := ScoreCandidates(in, stats.Prior, CandidatePolicyPace)
		// The gateway candidate's κ term is unchanged, so with unknown headroom it scores the expected value.
		if dispatch.recorded != 0 && !in[1].Headroom.Known && *got.Scores[1].Score != dispatch.recorded {
			t.Fatalf("dispatch %d: gateway score %v, want %v", i+1, *got.Scores[1].Score, dispatch.recorded)
		}
		out = append(out, got)
	}
	return out
}

// The replay: without the fixes every candidate's headroom is unknown and twelve of fifteen would go to the
// gateway candidate. With the cold-start fix alone no dispatch is locked there; with all four, every candidate's
// headroom is known and the quota pressure decides.
func TestReplayRoutingTrialDevDispatches(t *testing.T) {
	now := time.Date(2026, 11, 26, 7, 35, 0, 0, time.UTC)

	t.Run("headroom unknown everywhere", func(t *testing.T) {
		s, d := routingRigL2(t)
		for i, c := range replayTrial(t, s, d, now) {
			if c.Index != 0 || c.Reason != DispatchFirst {
				t.Errorf("dispatch %d: chose %d (%s), want the untried first candidate: %+v", i+1, c.Index, c.Reason, c.Scores)
			}
		}
	})

	t.Run("all four fixes", func(t *testing.T) {
		s, d := routingRigL2(t)
		putRcLaunchersL2(t, s, map[string][]proto.Launcher{
			"m1": {{Name: "agy", Source: "agy", Agent: "agy"}},
			"m2": {{Name: "agy", Source: "agy", Agent: "agy"}},
		})
		putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw-claude", Agent: "claude", BaseURL: "https://gw.example", Model: "claude-opus-5-5"}})
		d.accounts = []proto.UsageAccount{antigravityAccount(now)}
		d.capacity = proto.CapacitySnapshot{CheckedAt: now, Providers: []proto.ProviderCapacity{{Provider: "claude", Accounts: 3, Available: 2}}}
		choices := replayTrial(t, s, d, now)
		gateway := 0
		for i, c := range choices {
			for j, line := range c.Scores {
				if !line.Headroom.Known {
					t.Errorf("dispatch %d candidate %d: headroom unknown: %+v", i+1, j, line.Headroom)
				}
			}
			if c.Index == 1 {
				gateway++
			}
			if trialDispatches[i].samples > 0 && c.Index == 1 {
				t.Errorf("dispatch %d: locked on the gateway candidate again: %+v", i+1, c.Scores)
			}
		}
		// With no samples, the gateway pool's larger headroom (two schedulable accounts) wins the first three.
		if gateway != 3 {
			t.Errorf("gateway candidate chosen %d times, want the three cold dispatches", gateway)
		}
	})
}
