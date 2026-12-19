package models

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// A tier marked balanced must be able to work as a balanced pool (paced, two or more candidates) on every write path,
// not only Settings: otherwise it is stored marked, picks run as ordered or single, and the cards still say balanced
// (#30094 review).
func TestCheckModelTiersRefusesABalancedTierThatCannotBeOne(t *testing.T) {
	two := []TierCandidate{{Launcher: "claude", Model: "a"}, {Launcher: "claude", Model: "b"}}
	for name, tc := range map[string]struct {
		tier ModelTier
		ok   bool
	}{
		"paced pool":       {ModelTier{Launcher: "claude", Model: "a", Candidates: two, Balanced: true}, true},
		"ordered":          {ModelTier{Launcher: "claude", Model: "a", Candidates: two, CandidatePolicy: CandidatePolicyOrdered, Balanced: true}, false},
		"one candidate":    {ModelTier{Launcher: "claude", Model: "a", Balanced: true}, false},
		"ordered unmarked": {ModelTier{Launcher: "claude", Model: "a", Candidates: two, CandidatePolicy: CandidatePolicyOrdered}, true},
	} {
		err := checkModelTiers(map[string]ModelTier{"dev": tc.tier}, 1, nil, nil)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok %v", name, err, tc.ok)
		}
	}
}

func TestKeepBalancedOnlyWhileThePoolStillWorks(t *testing.T) {
	two := []TierCandidate{{Launcher: "claude", Model: "a"}, {Launcher: "claude", Model: "b"}}
	pool := ModelTier{Launcher: "claude", Model: "a", Candidates: two, Balanced: true}
	for name, tc := range map[string]struct {
		edited, previous ModelTier
		want             bool
	}{
		"still paced":  {ModelTier{Launcher: "claude", Model: "a", Candidates: two}, pool, true},
		"made ordered": {ModelTier{Launcher: "claude", Model: "a", Candidates: two, CandidatePolicy: CandidatePolicyOrdered}, pool, false},
		"one left":     {ModelTier{Launcher: "claude", Model: "a"}, pool, false},
		"never a pool": {ModelTier{Launcher: "claude", Model: "a", Candidates: two}, ModelTier{Launcher: "claude"}, false},
	} {
		if got := keepBalanced(tc.edited, tc.previous); got != tc.want {
			t.Errorf("%s: keepBalanced = %v, want %v", name, got, tc.want)
		}
	}
}

// The routes: PUT /model-profiles refuses balanced with ordered; the collaboration role editor, which always sends
// ordered for several candidates and never balanced, saves its edit and ends the pool instead of storing a dead mark.
func TestBalancedTierWritePaths(t *testing.T) {
	_, h := newProfileRouteTestComponent(t)
	cands := `[{"launcher":"claude","model":"a"},{"launcher":"claude","model":"b"}]`
	put := func(path, body string) int { return h.do(http.MethodPut, path, body).Code }
	if code := put("/api/v1/model-profiles/custom", `{"revision":0,"name":"Custom","tiers":{"dev":{"launcher":"claude","model":"a","candidates":`+cands+`,"candidate_policy":"ordered","balanced":true}}}`); code != http.StatusBadRequest {
		t.Fatalf("profile PUT with balanced + ordered: %d, want 400", code)
	}
	if code := put("/api/v1/model-profiles/custom", `{"revision":0,"name":"Custom","tiers":{"dev":{"launcher":"claude","model":"a","candidates":`+cands+`,"candidate_policy":"pace","balanced":true}}}`); code != http.StatusOK {
		t.Fatalf("profile PUT with a paced pool: %d", code)
	}
	if code := put("/api/v1/model-profiles/custom", `{"revision":1,"name":"Custom","tiers":{"dev":{"launcher":"claude","model":"a","candidates":`+cands+`,"candidate_policy":"ordered"}}}`); code != http.StatusOK {
		t.Fatalf("older-client profile PUT making the pool ordered: %d", code)
	}
	if tier := readTestModelProfiles(t, h).Profiles[0].Tiers["dev"]; tier.Balanced {
		t.Fatalf("an ordered tier kept balanced: %+v", tier)
	}

	roles := readTestModelRoles(t, h)
	path := "/api/v1/model-roles/0-pool"
	save := func(body string) {
		t.Helper()
		if response := h.do(http.MethodPut, path, body); response.Code != http.StatusOK {
			t.Fatalf("save role %s: %d %s", body, response.Code, response.Body.String())
		}
	}
	// A new role with several candidates starts ordered; an edit makes it a paced, balanced pool.
	save(fmt.Sprintf(`{"revision":%d,"display_name":"Pool","launcher":"claude","model":"a","candidates":%s}`, roles.Revision, cands))
	roles = readTestModelRoles(t, h)
	save(fmt.Sprintf(`{"revision":%d,"display_name":"Pool","launcher":"claude","model":"a","candidates":%s,"candidate_policy":"pace","balanced":true}`, roles.Revision, cands))
	roles = readTestModelRoles(t, h)
	if !roles.Roles["0-pool"].Balanced {
		t.Fatalf("pool role not balanced: %+v", roles.Roles["0-pool"])
	}
	edit := fmt.Sprintf(`{"revision":%d,"display_name":"Pool 2","launcher":"claude","model":"a","candidates":%s,"candidate_policy":"ordered"}`, roles.Revision, cands)
	if response := h.do(http.MethodPut, path, edit); response.Code != http.StatusOK {
		b, _ := json.Marshal(response.Body.String())
		t.Fatalf("role editor edit: %d %s", response.Code, b)
	}
	if role := readTestModelRoles(t, h).Roles["0-pool"]; role.Balanced || role.DisplayName != "Pool 2" {
		t.Fatalf("role editor's ordered edit: %+v", role)
	}
}
