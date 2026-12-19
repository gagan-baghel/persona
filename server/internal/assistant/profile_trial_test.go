package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// ModelRoutingTrialSummaries mirrors db.DB.ModelRoutingTrialSummaries in memory for assistant tests.
func (m *memStore) ModelRoutingTrialSummaries(_ context.Context, since time.Time) ([]db.ModelRoutingTrialSummary, error) {
	routing := m.ModelRoutings()
	decisionKey := func(r db.ModelRoutingRow) string {
		if r.SessionID != "" {
			return "s:" + r.SessionID
		}
		return fmt.Sprintf("r:%s:%s:%d:%d", r.TodoID, r.PlanID, r.TaskIndex, r.At.UnixNano())
	}
	activeByKey := map[string]db.ModelRoutingRow{}
	for _, r := range routing {
		if r.Active && !r.At.Before(since.Add(-time.Minute)) {
			activeByKey[decisionKey(r)] = r
		}
	}
	type profKey struct{ profile, decision string }
	trials := map[profKey]db.ModelRoutingRow{}
	for _, r := range routing {
		if !r.Active && !r.At.Before(since) {
			trials[profKey{r.ProfileID, decisionKey(r)}] = r
		}
	}
	counts := map[string]*db.ModelRoutingTrialSummary{}
	for _, r := range trials {
		sum := counts[r.ProfileID]
		if sum == nil {
			sum = &db.ModelRoutingTrialSummary{ProfileID: r.ProfileID}
			counts[r.ProfileID] = sum
		}
		sum.Dispatches++
		if a, ok := activeByKey[decisionKey(r)]; ok && (r.Launcher != a.Launcher || r.Model != a.Model) {
			sum.WouldSwitch++
		}
	}
	out := make([]db.ModelRoutingTrialSummary, 0, len(counts))
	for _, sum := range counts {
		out = append(out, *sum)
	}
	slices.SortFunc(out, func(a, b db.ModelRoutingTrialSummary) int { return cmp.Compare(a.ProfileID, b.ProfileID) })
	return out, nil
}

// Trials run on their own goroutine in production; the package's tests run them in place so rows are there to read.
func init() { models.StartTrial = func(f func()) { f() } }

// Every active dispatch trials each inactive profile (capped at 20, stable ID order), resolves by name or alias,
// writes active=false rows with per-candidate scores when multiple candidates exist, skips profiles without the tier,
// and never starts anything extra (#14702).
func TestDispatchTrialsInactiveProfiles(t *testing.T) {
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "fast", Model: "m-fast"}}
	st := &memStore{}
	s := newServiceOn(t, f, st)
	ctx := context.Background()

	profiles := []models.ModelProfile{
		{ID: "active-prof", Name: "Active", Tiers: map[string]models.ModelTier{
			"dev": {Launcher: "claude", Model: "m-active"},
		}},
		// Resolved by alias "dev", with two candidates so scores/headroom detail is recorded.
		{ID: "z-alias", Name: "Z Alias", Tiers: map[string]models.ModelTier{
			"coding": {
				Launcher:   "fast",
				Model:      "m-fast",
				Aliases:    []string{"dev"},
				Candidates: []models.TierCandidate{{Launcher: "fast", Model: "m-fast"}, {Launcher: "claude", Model: "m-alt"}},
			},
		}},
		// Has no "dev" tier: must write nothing.
		{ID: "a-notier", Name: "No Tier", Tiers: map[string]models.ModelTier{
			"deploy": {Launcher: "claude", Model: "m-deploy"},
		}},
	}
	// Add 22 more inactive profiles with "dev" so total inactive profiles with/without tier exceeds maxModelProfiles (20).
	for i := 1; i <= 22; i++ {
		id := fmt.Sprintf("p-%02d", i)
		profiles = append(profiles, models.ModelProfile{
			ID:   id,
			Name: id,
			Tiers: map[string]models.ModelTier{
				"dev": {Launcher: "fast", Model: fmt.Sprintf("m-%02d", i)},
			},
		})
	}
	if err := st.PutSetting(ctx, models.ModelProfilesKey, models.ModelProfiles{Revision: 1, Profiles: profiles}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "active-prof"}); err != nil {
		t.Fatal(err)
	}

	activePick, err := s.models().PickTierCandidate(ctx, "dev", models.TierFacts{Machine: "server"})
	if err != nil {
		t.Fatal(err)
	}
	row := models.ModelRoutingOf(activePick, "server")
	row.TodoID, row.PlanID, row.TaskIndex, row.SessionID = "todo-1", "plan-1", 0, "sess-1"
	s.models().RecordModelRouting(ctx, row)

	rows := st.ModelRoutings()
	// 1 active row + at most 20 inactive profiles considered: "a-notier" is #1 in sorted ID order (writes nothing),
	// followed by p-01..p-19 (19 rows). Total = 1 active + 19 trial rows = 20 rows; z-alias and p-20..p-22 are beyond the 20-profile cap.
	if len(rows) != 20 {
		t.Fatalf("got %d model_routing rows, want 20 (1 active + 19 trials)", len(rows))
	}
	if !rows[0].Active || rows[0].ProfileID != "active-prof" {
		t.Fatalf("first row must be active: %+v", rows[0])
	}
	for i, tr := range rows[1:] {
		wantID := fmt.Sprintf("p-%02d", i+1)
		if tr.Active || tr.ProfileID != wantID || tr.TodoID != "todo-1" || tr.PlanID != "plan-1" || tr.SessionID != "sess-1" || !tr.At.Equal(rows[0].At) {
			t.Fatalf("trial[%d] = %+v, want inactive %s matching active decision", i, tr, wantID)
		}
	}

	// Now test with just active-prof, a-notier, and z-alias to verify alias resolution and multi-candidate score detail.
	st.SetModelRoutings(nil)
	if err := st.PutSetting(ctx, models.ModelProfilesKey, models.ModelProfiles{Revision: 2, Profiles: profiles[:3]}); err != nil {
		t.Fatal(err)
	}
	s.models().RecordModelRouting(ctx, row)
	rows = st.ModelRoutings()
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2 (active + z-alias): %+v", len(rows), rows)
	}
	tr := rows[1]
	if tr.Active || tr.ProfileID != "z-alias" || tr.Tier != "coding" || tr.Candidate != 0 || tr.Of != 2 || tr.Launcher != "fast" || tr.Model != "m-fast" {
		t.Fatalf("alias trial row = %+v", tr)
	}
	var detail models.ModelRoutingDetail
	if err := json.Unmarshal(tr.Detail, &detail); err != nil || len(detail.Scores) != 2 || detail.Scores[0].Score == nil {
		t.Fatalf("trial detail missing per-candidate scores: %s (%v)", tr.Detail, err)
	}
	if len(startsOf(f)) != 0 {
		t.Fatalf("trials must never start sessions, got %d starts", len(startsOf(f)))
	}
}

func TestModelProfileCandidatesRouteRegistered(t *testing.T) {
	const route = "GET /api/v1/model-profiles/{id}/candidates"
	if !slices.Contains(assistantwire.Routes, route) {
		t.Fatalf("assistantwire.Routes missing %q", route)
	}
	s, _, _ := modelService(t)
	if !slices.Contains(s.Routes(), route) {
		t.Fatalf("Service.Routes missing %q", route)
	}
}
