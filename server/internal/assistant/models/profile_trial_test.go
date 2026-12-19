package models

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// trialTestStore wraps memStore with programmable failure on trial writes and summaries, and optional 14-day
// efficiency samples.
type trialTestStore struct {
	*memStoreL3
	failTrialWrite error
	failSummaries  error
	samples        map[string][]db.ModelRoutingSample
}

func (ts *trialTestStore) ModelRoutingTrialSummaries(ctx context.Context, since time.Time) ([]db.ModelRoutingTrialSummary, error) {
	if ts.failSummaries != nil {
		return nil, ts.failSummaries
	}
	return ts.memStoreL3.ModelRoutingTrialSummaries(ctx, since)
}

func (ts *trialTestStore) PutModelRouting(ctx context.Context, r db.ModelRoutingRow) error {
	if !r.Active && ts.failTrialWrite != nil {
		return ts.failTrialWrite
	}
	return ts.memStoreL3.PutModelRouting(ctx, r)
}

func (ts *trialTestStore) ModelRoutingSamples(_ context.Context, tier string, _, _ time.Time, _ int) ([]db.ModelRoutingSample, error) {
	return ts.samples[tier], nil
}

// A real dispatch start is completely unaffected when trial scoring panics or trial writes fail (#14702).
func TestDispatchStartUnaffectedByTrialErrors(t *testing.T) {
	syncTrialsL3(t)
	cases := []struct {
		name           string
		panicOnTrial   bool
		failTrialWrite error
	}{
		{name: "trial scorer panic", panicOnTrial: true},
		{name: "trial store write error", failTrialWrite: errors.New("disk full")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "fast"}}
			ts := &trialTestStore{memStoreL3: newMemStoreL3(), failTrialWrite: tc.failTrialWrite}
			s := newServiceOn(t, f, ts)
			ctx := context.Background()
			ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{
				{ID: "perf", Name: "Perf", Tiers: map[string]ModelTier{"dev": {Launcher: "claude", Model: "m-perf"}}},
				{ID: "econ", Name: "Econ", Tiers: map[string]ModelTier{
					"dev": {Launcher: "fast", Model: "m-econ", Candidates: []TierCandidate{{Launcher: "fast", Model: "m-econ"}, {Launcher: "claude", Model: "m-fb"}}},
				}},
			}}
			if err := ts.PutSetting(ctx, ModelProfilesKey, ps); err != nil {
				t.Fatal(err)
			}
			if err := ts.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "perf"}); err != nil {
				t.Fatal(err)
			}
			if tc.panicOnTrial {
				s.tierRank = func(_ context.Context, in TierRankInput) (int, string, bool) {
					if !in.Active {
						panic("simulated trial scoring panic")
					}
					return 0, DispatchFirst, true
				}
			}

			pick, err := s.PickTierCandidate(ctx, "dev", TierFacts{Machine: "server"})
			if err != nil {
				t.Fatal(err)
			}
			row := ModelRoutingOf(pick, "server")
			row.TodoID, row.SessionID = "todo-ok", "sess-ok"
			s.RecordModelRouting(ctx, row)

			rows := ts.ModelRoutings()
			if len(rows) != 1 || !rows[0].Active || rows[0].ProfileID != "perf" {
				t.Fatalf("active row must still be recorded cleanly: %+v", rows)
			}
		})
	}
}

// GET /api/v1/model-profiles includes trial{days:7,dispatches,would_switch} on inactive profiles only and omits it on
// the active profile (#14702).
func TestModelProfilesViewTrialSummary(t *testing.T) {
	s, _, st := modelServiceL3(t)
	ctx := context.Background()
	storeProfiles(t, st,
		ModelProfile{ID: "perf", Name: "Performance", Tiers: map[string]ModelTier{"dev": {Launcher: "claude", Model: "m1"}}},
		ModelProfile{ID: "econ", Name: "Economy", Tiers: map[string]ModelTier{"dev": {Launcher: "codex", Model: "m2"}}},
		ModelProfile{ID: "idle", Name: "Idle"},
	)
	if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "perf"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, r := range []db.ModelRoutingRow{
		// Decision 1: econ differs -> would_switch = 1
		{At: now.Add(-time.Hour), SessionID: "s-1", ProfileID: "perf", Active: true, Tier: "dev", Launcher: "claude", Model: "m1", Reason: "only"},
		{At: now.Add(-time.Hour), SessionID: "s-1", ProfileID: "econ", Active: false, Tier: "dev", Launcher: "codex", Model: "m2", Reason: "only"},
		// Decision 2: econ matches -> would_switch unchanged
		{At: now.Add(-30 * time.Minute), SessionID: "s-2", ProfileID: "perf", Active: true, Tier: "dev", Launcher: "claude", Model: "m1", Reason: "only"},
		{At: now.Add(-30 * time.Minute), SessionID: "s-2", ProfileID: "econ", Active: false, Tier: "dev", Launcher: "claude", Model: "m1", Reason: "only"},
		// Old decision (9 days ago): ignored
		{At: now.AddDate(0, 0, -9), SessionID: "s-old", ProfileID: "perf", Active: true, Tier: "dev", Launcher: "claude", Model: "m1", Reason: "only"},
		{At: now.AddDate(0, 0, -9), SessionID: "s-old", ProfileID: "econ", Active: false, Tier: "dev", Launcher: "codex", Model: "m2", Reason: "only"},
	} {
		if err := st.PutModelRouting(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	w := request(s, http.MethodGet, "/api/v1/model-profiles", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/model-profiles: %d %s", w.Code, w.Body.String())
	}
	var raw struct {
		Profiles []map[string]json.RawMessage `json:"profiles"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]json.RawMessage{}
	for _, p := range raw.Profiles {
		var id string
		_ = json.Unmarshal(p["id"], &id)
		byID[id] = p
	}
	if _, hasTrial := byID["perf"]["trial"]; hasTrial {
		t.Fatalf("active profile must omit trial, got %s", byID["perf"]["trial"])
	}
	checkTrial := func(id string, want ModelProfileTrial) {
		t.Helper()
		rawTrial, ok := byID[id]["trial"]
		if !ok {
			t.Fatalf("inactive profile %s missing trial", id)
		}
		var got ModelProfileTrial
		if err := json.Unmarshal(rawTrial, &got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("profile %s trial = %+v, want %+v", id, got, want)
		}
	}
	checkTrial("econ", ModelProfileTrial{Days: 7, Dispatches: 2, WouldSwitch: 1})
	checkTrial("idle", ModelProfileTrial{Days: 7, Dispatches: 0, WouldSwitch: 0})
}

// GET /api/v1/model-profiles/{id}/candidates returns the exact contract shape (0-based index, known/stale/unknown
// headroom never shown as full, 14-day stats) and 404 on an unknown profile id (#14702).
func TestModelProfileCandidatesEndpoint(t *testing.T) {
	now := time.Now().UTC()
	f := newFakeHub().withMachine()
	ts := &trialTestStore{
		memStoreL3: newMemStoreL3(),
		samples: map[string][]db.ModelRoutingSample{
			"dev": {
				{Tier: "dev", Launcher: "gw-claude", Model: "m-a", ActualMinutes: 10, FirstPass: true},
				{Tier: "dev", Launcher: "gw-claude", Model: "m-a", ActualMinutes: 20, FirstPass: false},
				{Tier: "dev", Launcher: "gw-claude", Model: "m-a", ActualMinutes: 30, FirstPass: true},
			},
		},
	}
	s := newServiceOn(t, f, ts)
	ctx := context.Background()
	setSettings(t, s, func(v *rootSettings) { v.MachineID = "server" })

	// Managed launchers map launcher names to their upstream providers (claude, codex, unknown-api).
	if err := ts.PutSetting(ctx, LaunchersManagedKey, []StoredLauncher{
		{ManagedLauncher: proto.ManagedLauncher{Name: "gw-claude", Agent: "claude"}},
		{ManagedLauncher: proto.ManagedLauncher{Name: "gw-codex", Agent: "codex"}},
		{ManagedLauncher: proto.ManagedLauncher{Name: "third-party", Agent: ""}},
	}); err != nil {
		t.Fatal(err)
	}
	// Fresh claude account (17% headroom) and stale codex account (must report known=false, stale=true, never full).
	staleAcct := proto.UsageAccount{
		ID: "codex-1", Provider: "codex", Stale: true, SampledAt: now.Add(-2 * time.Hour),
		Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")},
	}
	freshAcct := proto.UsageAccount{
		ID: "claude-1", Provider: "claude", SampledAt: now,
		Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")},
	}
	s.host.(*serviceHost).devs = &fleetDevsL3{accounts: []proto.UsageAccount{freshAcct, staleAcct}}

	ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{
		{
			ID:   "economy",
			Name: "Economy",
			Tiers: map[string]ModelTier{
				"dev": {
					Launcher: "gw-claude",
					Model:    "m-a",
					Candidates: []TierCandidate{
						{Launcher: "gw-claude", Model: "m-a"},
						{Launcher: "gw-codex", Model: "m-b"},
						{Launcher: "third-party", Model: "m-c"},
					},
				},
			},
		},
	}}
	if err := ts.PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}

	// 404 on unknown profile id.
	if w := request(s, http.MethodGet, "/api/v1/model-profiles/nonexistent/candidates", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown profile status = %d, want 404 (%s)", w.Code, w.Body.String())
	}

	w := request(s, http.MethodGet, "/api/v1/model-profiles/economy/candidates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET candidates: %d %s", w.Code, w.Body.String())
	}
	var got ModelProfileCandidatesView
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Days != 14 {
		t.Fatalf("days = %d, want 14", got.Days)
	}
	dev := got.Tiers["dev"]
	if len(dev) != 3 {
		t.Fatalf("dev candidates = %+v, want 3", dev)
	}
	// Candidate 0: fresh claude -> known=true, ~17%, stale=false, 3 samples (p50=20, first_pass=2/3).
	if dev[0].Index != 0 || dev[0].Launcher != "gw-claude" || dev[0].Model != "m-a" ||
		!dev[0].Headroom.Known || dev[0].Headroom.Stale || math.Abs(dev[0].Headroom.Percent-17.0) > 0.2 ||
		dev[0].Stats.N != 3 || dev[0].Stats.MinutesP50 == nil || *dev[0].Stats.MinutesP50 != 20 ||
		dev[0].Stats.FirstPass == nil || math.Abs(*dev[0].Stats.FirstPass-2.0/3.0) > 1e-6 {
		t.Fatalf("candidate 0 = %+v", dev[0])
	}
	// Candidate 1: stale codex -> known=false, percent=0, stale=true (never shown as full).
	if dev[1].Index != 1 || dev[1].Launcher != "gw-codex" || dev[1].Headroom.Known || !dev[1].Headroom.Stale || dev[1].Headroom.Percent != 0 || dev[1].Stats.N != 0 ||
		dev[1].Stats.MinutesP50 != nil || dev[1].Stats.FirstPass != nil {
		t.Fatalf("candidate 1 = %+v", dev[1])
	}
	// Candidate 2: unreadable provider -> known=false, percent=0, stale=false (never shown as full).
	if dev[2].Index != 2 || dev[2].Launcher != "third-party" || dev[2].Headroom.Known || dev[2].Headroom.Stale || dev[2].Headroom.Percent != 0 {
		t.Fatalf("candidate 2 = %+v", dev[2])
	}
}

// A dispatch does not wait for its trial: the active row is written, and the trial runs on its own (#14702).
func TestDispatchDoesNotWaitForTheTrial(t *testing.T) {
	syncTrialsL3(t)
	var pending []func()
	StartTrial = func(f func()) { pending = append(pending, f) }
	t.Cleanup(func() { StartTrial = func(f func()) { f() } })
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "fast"}}
	st := newMemStoreL3()
	s := newServiceOn(t, f, st)
	ctx := context.Background()
	ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{
		{ID: "perf", Name: "Perf", Tiers: map[string]ModelTier{"dev": {Launcher: "claude", Model: "m-perf"}}},
		{ID: "econ", Name: "Econ", Tiers: map[string]ModelTier{"dev": {Launcher: "fast", Model: "m-econ"}}},
	}}
	if err := st.PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "perf"}); err != nil {
		t.Fatal(err)
	}
	pick, err := s.PickTierCandidate(ctx, "dev", TierFacts{Machine: "server"})
	if err != nil {
		t.Fatal(err)
	}
	row := ModelRoutingOf(pick, "server")
	row.SessionID = "sess-async"
	s.RecordModelRouting(ctx, row)
	if rows := st.ModelRoutings(); len(rows) != 1 || !rows[0].Active || len(pending) != 1 {
		t.Fatalf("before the trial runs: rows %+v, pending trials %d; want the active row only and one trial queued", rows, len(pending))
	}
	pending[0]()
	if rows := st.ModelRoutings(); len(rows) != 2 || rows[1].Active || rows[1].ProfileID != "econ" || rows[1].SessionID != "sess-async" {
		t.Fatalf("after the trial: %+v", rows)
	}
}

// A trial also finds another profile's tier by the active tier's aliases, not only by its own name (#14702).
func TestTrialMatchesTheActiveTiersAliases(t *testing.T) {
	syncTrialsL3(t)
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "fast"}}
	st := newMemStoreL3()
	s := newServiceOn(t, f, st)
	ctx := context.Background()
	ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{
		{ID: "perf", Name: "Perf", Tiers: map[string]ModelTier{"review": {Launcher: "claude", Model: "m-perf", Aliases: []string{"check"}}}},
		{ID: "old", Name: "Old", Tiers: map[string]ModelTier{"check": {Launcher: "fast", Model: "m-old"}}},
	}}
	if err := st.PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "perf"}); err != nil {
		t.Fatal(err)
	}
	pick, err := s.PickTierCandidate(ctx, "check", TierFacts{Machine: "server"})
	if err != nil {
		t.Fatal(err)
	}
	row := ModelRoutingOf(pick, "server")
	row.SessionID = "sess-alias"
	s.RecordModelRouting(ctx, row)
	rows := st.ModelRoutings()
	if len(rows) != 2 || rows[0].Tier != "review" || rows[1].ProfileID != "old" || rows[1].Tier != "check" || rows[1].Model != "m-old" {
		t.Fatalf("rows = %+v, want the active review row and a trial on old's check tier", rows)
	}
}

// When the trial counts cannot be read, no profile shows a trial rather than a wrong 0 (#14702).
func TestTrialSummariesUnknownWhenTheStoreFails(t *testing.T) {
	ts := &trialTestStore{memStoreL3: newMemStoreL3(), failSummaries: errors.New("db down")}
	s := newServiceOn(t, newFakeHub(), ts)
	if got, ok := s.ModelProfileTrialSummaries(context.Background(), time.Now().UTC()); ok || got != nil {
		t.Fatalf("summaries = %v, %v; want nil, false", got, ok)
	}
	ok := &trialTestStore{memStoreL3: newMemStoreL3()}
	s = newServiceOn(t, newFakeHub(), ok)
	if got, known := s.ModelProfileTrialSummaries(context.Background(), time.Now().UTC()); !known || len(got) != 0 {
		t.Fatalf("summaries on an empty store = %v, %v; want empty, true", got, known)
	}
}

type trialUsageReads struct {
	*fleetDevsL3
	reads int
}

func (d *trialUsageReads) UsageAccounts(ctx context.Context) []proto.UsageAccount {
	d.reads++
	return d.fleetDevsL3.UsageAccounts(ctx)
}

func TestProfileTrialDispatchSnapshot(t *testing.T) {
	ctx := context.Background()
	s := newServiceOn(t, newFakeHub().withMachine(), newMemStoreL3())
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "claude", Agent: "claude"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "codex", Agent: "codex"}},
	)
	now := time.Now()
	devs := &trialUsageReads{fleetDevsL3: &fleetDevsL3{accounts: []proto.UsageAccount{{ID: "sample", Provider: "claude", SampledAt: now, Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")}}}}}
	s.host.(*serviceHost).devs = devs
	p := ModelProfile{ID: "sample", Tiers: map[string]ModelTier{"dev": {Launcher: "claude", Model: "m-a"}}}
	facts := TierFacts{Machine: "server"}
	for _, reason := range []string{TierReasonOnly, DispatchKept} {
		devs.reads = 0
		pick, err := s.pickTierCandidateKeeping(ctx, &p, true, "dev", facts)
		if err != nil || pick.Reason != reason || devs.reads != 1 {
			t.Fatalf("want %s with one usage read, got %s reads=%d err=%v", reason, pick.Reason, devs.reads, err)
		}
		var detail ModelRoutingDetail
		if err := json.Unmarshal(ModelRoutingOf(pick, "server").Detail, &detail); err != nil {
			t.Fatal(err)
		}
		if h := detail.Headroom; h == nil || !h.Known || h.Stale || (reason == TierReasonOnly && math.Abs(h.Percent-17) > 0.2) ||
			(reason == DispatchKept && (h.Percent != 0 || h.RecoversAt == nil || !h.RecoversAt.Equal(*devs.accounts[0].Windows[0].ResetsAt))) {
			t.Fatalf("%s snapshot = %+v", reason, h)
		}
		if reason == TierReasonOnly {
			devs.accounts[0].Windows[0].UsedPercent = 100
		}
		facts.Keep = &TierKeep{Prev: TaskDispatch{Tier: "dev", Candidate: 0, Of: 1, Launcher: "claude", Model: "m-a", Reason: DispatchFirst}}
	}
}

func TestModelProfileMachinePreview(t *testing.T) {
	ctx := context.Background()
	st := newMemStoreL3()
	s := newServiceOn(t, newFakeHub().withMachine(), st)
	setSettings(t, s, func(v *rootSettings) { v.MachineID = "server" })
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "claude", Agent: "claude"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "codex", Agent: "codex"}},
	)
	now := time.Now()
	account := func(id, provider string, used float64) proto.UsageAccount {
		return proto.UsageAccount{ID: id + "-" + provider, Provider: provider, MachineIDs: []wireids.MachineID{wireids.MachineID(id)}, SampledAt: now, Windows: []proto.UsageWindow{paceAt(now, "5h", 300, 4*time.Hour, used, "")}}
	}
	s.host.(*serviceHost).devs = &fleetDevsL3{accounts: []proto.UsageAccount{account("server", "claude", 60), account("server", "codex", 0), account("other", "claude", 100), account("other", "codex", 0)}}
	tier := ModelTier{Launcher: "claude", Model: "m-a", Candidates: []TierCandidate{{Launcher: "claude", Model: "m-a"}, {Launcher: "codex", Model: "m-b"}}}
	balanced := tier
	balanced.Balanced = true
	ps := ModelProfiles{Revision: 1, Profiles: []ModelProfile{{ID: "sample", Name: "Sample", Tiers: map[string]ModelTier{"dev": tier, "fast": balanced}}}}
	if err := st.PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", "?machine=", "?machine=other"} {
		w := request(s, http.MethodGet, "/api/v1/model-profiles/sample/candidates"+query, "")
		var view ModelProfileCandidatesView
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body.String())
		}
		for name, tier := range ps.Profiles[0].Tiers {
			rows := view.Tiers[name]
			other := query == "?machine=other"
			wantSecond := tier.Balanced || other
			if len(rows) != 2 || rows[0].WouldPick == wantSecond || rows[1].WouldPick != wantSecond || !rows[0].Headroom.Known || rows[1].Score == nil {
				t.Fatalf("%s %s: %+v", query, name, rows)
			}
			if other {
				if rows[0].Skip != DispatchQuota || rows[0].Score != nil || rows[0].Headroom.Percent != 0 {
					t.Fatalf("exhausted: %+v", rows)
				}
			} else if rows[0].Score == nil || *rows[0].Score <= *rows[1].Score || rows[0].Skip != "" {
				t.Fatalf("default scores: %+v", rows)
			}
		}
	}
}
