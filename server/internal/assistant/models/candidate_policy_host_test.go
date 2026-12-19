package models

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// policyService is the root's policyService (candidate_policy_test, kept there for the root's own tests): machine
// server lists claude and codex, both checked healthy, with one Claude account and the economy profile in use with an
// ordered and a pace tier.
func policyService(t *testing.T) (*Component, *fleetDevsT5, *serviceHost) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "codex"}}
	s := newTestService(t, f)
	now := time.Now().UTC()
	d := newFleetDevsT5()
	d.accounts = []proto.UsageAccount{{
		ID: "claude-policy", Provider: "claude", SampledAt: now,
		Windows: []proto.UsageWindow{
			paceAt(now, "5h", 300, time.Hour, 5, ""),
			paceAt(now, "7d", 10080, 4*24*time.Hour, 55, ""),
		},
	}}
	withRootHostL2(f)
	f.setDevsT5(d)
	s.RecordHealth(context.Background(), "server", "claude", HealthResult{Ok: true, Agent: "claude", Source: HealthSourceCheck})
	s.RecordHealth(context.Background(), "server", "codex", HealthResult{Ok: true, Agent: "codex", Source: HealthSourceCheck})
	putTierProfilesL3(t, s, "economy", map[string]ModelTier{
		"ordered": policyTier(CandidatePolicyOrdered),
		"pace":    policyTier(""),
	}, nil)
	return s, d, f
}

func TestOrderedTierPickAndRoutingRecords(t *testing.T) {
	s, _, _ := policyService(t)
	ctx := context.Background()
	pick, err := s.PickTierCandidate(ctx, "ordered", TierFacts{Machine: "server"})
	if err != nil {
		t.Fatal(err)
	}
	if pick.Candidate != 0 || pick.Reason != DispatchFirst || pick.Policy != CandidatePolicyOrdered ||
		len(pick.Scores) != 2 || math.Abs(pick.Scores[0].Headroom.Percent-35) > 1e-9 {
		t.Fatalf("ordered pick = %+v", pick)
	}
	dispatch := pick.Dispatch()
	if dispatch.Args["policy"] != CandidatePolicyOrdered {
		t.Fatalf("dispatch args = %+v, want policy ordered", dispatch.Args)
	}
	var detail ModelRoutingDetail
	if err := json.Unmarshal(ModelRoutingOf(pick, "server").Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Policy != CandidatePolicyOrdered {
		t.Fatalf("model_routing detail policy = %q, want ordered", detail.Policy)
	}

	view, err := s.ModelProfileCandidates(ctx, "economy")
	if err != nil {
		t.Fatal(err)
	}
	ordered, pace := view.Tiers["ordered"], view.Tiers["pace"]
	if len(ordered) != 2 || len(pace) != 2 {
		t.Fatalf("candidate view: ordered=%+v pace=%+v", ordered, pace)
	}
	if math.Abs(ordered[0].Headroom.Percent-35) > 1e-9 || !ordered[0].Headroom.Known || ordered[0].Headroom.RecoversAt != nil {
		t.Fatalf("ordered candidate status = %+v", ordered[0])
	}
	if !pace[0].Headroom.Known || pace[0].Headroom.Percent != 0 || pace[0].Headroom.RecoversAt == nil {
		t.Fatalf("pace candidate status = %+v", pace[0])
	}
}

func TestOrderedContinuationKeepsTheReserveCandidate(t *testing.T) {
	s, _, _ := policyService(t)
	ctx := context.Background()
	keep := func(tier string) *TierKeep {
		return &TierKeep{Prev: TaskDispatch{Tier: tier, Candidate: 0, Of: 2, Launcher: "claude", Model: "m0", Reason: DispatchFirst}}
	}
	ordered, err := s.PickTierCandidate(ctx, "ordered", TierFacts{Machine: "server", Keep: keep("ordered")})
	if err != nil {
		t.Fatal(err)
	}
	if ordered.Candidate != 0 || ordered.Reason != DispatchKept {
		t.Fatalf("ordered continuation = %+v, want candidate 0 kept", ordered)
	}
	pace, err := s.PickTierCandidate(ctx, "pace", TierFacts{Machine: "server", Keep: keep("pace")})
	if err != nil {
		t.Fatal(err)
	}
	if pace.Candidate != 1 || pace.Reason != DispatchSwitched || pace.Args["rule"] != SwitchQuota {
		t.Fatalf("pace continuation = %+v, want candidate 1 switched for quota", pace)
	}
}

func TestOrderedProfileTrialRecordsPolicy(t *testing.T) {
	s, _, _ := policyService(t)
	ctx := context.Background()
	ordered := policyTier(CandidatePolicyOrdered)
	ps := ModelProfiles{Revision: 2, Profiles: []ModelProfile{
		{ID: "active", Name: "Active", Tiers: map[string]ModelTier{"dev": {Launcher: "claude", Model: "m0"}}},
		{ID: "trial", Name: "Trial", Tiers: map[string]ModelTier{"dev": ordered}},
	}}
	if err := s.host.Store().PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	active := db.ModelRoutingRow{ProfileID: "active", Tier: "dev", At: time.Now().UTC(), Detail: json.RawMessage(`{"machine":"server"}`)}
	s.RecordTrialRoutings(ctx, active)
	rows := s.host.Store().(*platformtest.MemStore).ModelRoutings()
	if len(rows) != 1 || rows[0].ProfileID != "trial" || rows[0].Candidate != 0 {
		t.Fatalf("trial rows = %+v", rows)
	}
	var detail ModelRoutingDetail
	if err := json.Unmarshal(rows[0].Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Policy != CandidatePolicyOrdered {
		t.Fatalf("trial detail policy = %q, want ordered", detail.Policy)
	}
}

func TestCandidatePolicyPutPreservesOmissionAndResetsExplicitly(t *testing.T) {
	s, _, st := modelService(t)
	ctx := context.Background()
	storeProfiles(t, st, ModelProfile{ID: "custom", Name: "Custom", Tiers: map[string]ModelTier{"dev": {
		Launcher: "claude", Model: "m0", Description: "Development", CandidatePolicy: CandidatePolicyOrdered,
		Candidates: []TierCandidate{{Launcher: "claude", Model: "m0"}, {Launcher: "codex", Model: "m1"}},
	}}})
	read := func() (ModelTier, int64) {
		t.Helper()
		ps, _, err := s.ReadModelProfiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(ps.Profiles) != 1 {
			t.Fatalf("profiles = %+v", ps.Profiles)
		}
		return ps.Profiles[0].Tiers["dev"], ps.Revision
	}
	put := func(body string, status int) {
		t.Helper()
		r := request(s, http.MethodPut, "/api/v1/model-profiles/custom", body)
		if r.Code != status {
			t.Fatalf("PUT = %d, want %d: %s", r.Code, status, r.Body.String())
		}
	}

	tier, revision := read()
	put(fmt.Sprintf(`{"revision":%d,"name":"Custom","tiers":{"dev":{"launcher":"claude","model":"m2","description":"Development"}}}`, revision), http.StatusOK)
	tier, revision = read()
	if tier.CandidatePolicy != CandidatePolicyOrdered || tier.Model != "m2" || len(tier.Candidates) != 2 || tier.Candidates[0].Model != "m2" {
		t.Fatalf("older flat PUT lost hidden candidates or policy: %+v", tier)
	}

	// The older flat-shape rename path preserves the same hidden field.
	put(fmt.Sprintf(`{"revision":%d,"name":"Custom","tiers":{"coding":{"launcher":"claude","model":"m2","description":"Development"}}}`, revision), http.StatusOK)
	all, _, err := s.ReadModelProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	renamed, ok := all.Profiles[0].Tiers["coding"]
	if !ok || renamed.CandidatePolicy != CandidatePolicyOrdered || len(renamed.Candidates) != 2 {
		t.Fatalf("rename lost policy or candidates: %+v", all.Profiles[0].Tiers)
	}
	revision = all.Revision

	put(fmt.Sprintf(`{"revision":%d,"name":"Custom","tiers":{"coding":{"launcher":"claude","model":"m2","description":"Development","candidate_policy":"pace"}}}`, revision), http.StatusOK)
	all, _, err = s.ReadModelProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if all.Profiles[0].Tiers["coding"].CandidatePolicy != "" {
		t.Fatalf("explicit pace was not canonicalized: %+v", all.Profiles[0].Tiers["coding"])
	}
	revision = all.Revision

	put(fmt.Sprintf(`{"revision":%d,"name":"Custom","tiers":{"coding":{"launcher":"claude","model":"m2","description":"Development","candidate_policy":"ordered"}}}`, revision), http.StatusOK)
	all, _, err = s.ReadModelProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	revision = all.Revision
	put(fmt.Sprintf(`{"revision":%d,"name":"Custom","tiers":{"coding":{"launcher":"claude","model":"m2","description":"Development","candidate_policy":""}}}`, revision), http.StatusOK)
	all, _, err = s.ReadModelProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if all.Profiles[0].Tiers["coding"].CandidatePolicy != "" {
		t.Fatalf("explicit empty policy was not a reset: %+v", all.Profiles[0].Tiers["coding"])
	}

	before, puts := profileStoreSnapshot(st)
	bad := fmt.Sprintf(`{"revision":%d,"name":"Custom","tiers":{"coding":{"launcher":"claude","model":"m2","description":"Development","candidate_policy":"fastest"}}}`, all.Revision)
	if r := request(s, http.MethodPut, "/api/v1/model-profiles/custom", bad); r.Code != http.StatusBadRequest {
		t.Fatalf("invalid policy = %d, want 400: %s", r.Code, r.Body.String())
	}
	requireProfileStoreUnchanged(t, st, before, puts)
}

func TestCandidatePolicyInvalidPutIsLocalized(t *testing.T) {
	s, _, st := modelService(t)
	storeProfiles(t, st, ModelProfile{ID: "custom", Name: "Custom", Tiers: map[string]ModelTier{"dev": {Launcher: "claude"}}})
	revision := profilesOf(t, s).Revision
	for _, lang := range i18n.Langs {
		body := fmt.Sprintf(`{"revision":%d,"name":"Custom","tiers":{"dev":{"launcher":"claude","candidate_policy":"fastest"}}}`, revision)
		res, err := serveHTTP(context.Background(), s.host.(*serviceHost), assistantwire.HTTPRequest{
			Method: http.MethodPut,
			Path:   "/api/v1/model-profiles/custom",
			Header: map[string][]string{
				assistantwire.RoleHeader: {"full"},
				"Accept-Language":        {string(lang)},
			},
			Body: []byte(body),
		}, s.host.Lang)
		if err != nil {
			t.Fatal(err)
		}
		want := i18n.T(lang, "assistant-model_profiles.err_tier_candidate_policy", i18n.Args{"tier": "dev", "policy": "fastest"})
		if res.Status != http.StatusBadRequest || !strings.Contains(string(res.Body), want) {
			t.Fatalf("%s: %d %s, want %q", lang, res.Status, res.Body, want)
		}
	}
}

func TestOrderedCandidatePolicyConcurrentPicks(t *testing.T) {
	s, _, _ := policyService(t)
	const workers = 32
	errs := make(chan string, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pick, err := s.PickTierCandidate(context.Background(), "ordered", TierFacts{Machine: "server"})
			if err != nil {
				errs <- err.Error()
				return
			}
			if pick.Candidate != 0 || pick.Reason != DispatchFirst || pick.Policy != CandidatePolicyOrdered {
				errs <- fmt.Sprintf("pick = %+v", pick)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
