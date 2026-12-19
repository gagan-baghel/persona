package models

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestMergeTierInputKeepsPipelineDefaultsForAnOlderClient(t *testing.T) {
	contract := &assistantwire.RolePipelineStageContract{Artifact: true}
	was := map[string]ModelTier{"dev": {
		Launcher: "claude", PipelineKind: assistantwire.RolePipelineStageKindDesign,
		PipelineWorktree: assistantwire.OptionalBoolPtr(false), PipelineContract: contract,
	}}
	in := map[string]ModelTier{"dev": {Launcher: "claude", Model: "m2"}}
	got := mergeTierInput(was, in, map[string]map[string]json.RawMessage{"dev": {"launcher": nil, "model": nil}})["dev"]
	if got.PipelineKind != assistantwire.RolePipelineStageKindDesign || got.PipelineWorktree == nil || bool(*got.PipelineWorktree) ||
		got.PipelineContract == nil || !got.PipelineContract.Artifact || got.Model != "m2" {
		t.Fatalf("omitted pipeline defaults were not preserved: %+v", got)
	}
	sent := map[string]map[string]json.RawMessage{"dev": {"launcher": nil, "pipeline_kind": nil, "pipeline_worktree": nil, "pipeline_contract": nil}}
	in = map[string]ModelTier{"dev": {
		Launcher: "claude", PipelineKind: assistantwire.RolePipelineStageKindImplement,
		PipelineWorktree: assistantwire.OptionalBoolPtr(true), PipelineContract: &assistantwire.RolePipelineStageContract{Commit: true},
	}}
	got = mergeTierInput(was, in, sent)["dev"]
	if got.PipelineKind != assistantwire.RolePipelineStageKindImplement || got.PipelineWorktree == nil || !bool(*got.PipelineWorktree) ||
		got.PipelineContract == nil || !got.PipelineContract.Commit || got.PipelineContract.Artifact {
		t.Fatalf("explicit pipeline defaults were not applied: %+v", got)
	}
}

func TestModelProfilePutKeepsPipelineDefaultsWhenOmitted(t *testing.T) {
	_, h := newProfileRouteTestComponent(t)
	put := func(body string, status int) {
		t.Helper()
		if w := h.do(http.MethodPut, "/api/v1/model-profiles/roles", body); w.Code != status {
			t.Fatalf("save profile: %d %s", w.Code, w.Body.String())
		}
	}
	put(fmt.Sprintf(`{"revision":%d,"name":"Roles","tiers":{"dev":{"launcher":"claude","pipeline_kind":"implement","pipeline_worktree":false,"pipeline_contract":{"commit":true}}}}`,
		readTestModelProfiles(t, h).Revision), http.StatusOK)
	tier := func() ModelTier {
		t.Helper()
		v := readTestModelProfiles(t, h)
		i := slices.IndexFunc(v.Profiles, func(p ModelProfileView) bool { return p.ID == "roles" })
		if i < 0 {
			t.Fatalf("profile roles missing: %+v", v.Profiles)
		}
		return v.Profiles[i].Tiers["dev"]
	}
	if got := tier(); got.PipelineKind != assistantwire.RolePipelineStageKindImplement || got.PipelineWorktree == nil || bool(*got.PipelineWorktree) ||
		got.PipelineContract == nil || !got.PipelineContract.Commit {
		t.Fatalf("saved pipeline defaults = %+v", got)
	}
	// An older client that does not know the pipeline fields keeps them.
	put(fmt.Sprintf(`{"revision":%d,"name":"Roles","tiers":{"dev":{"launcher":"claude","model":"m2"}}}`, readTestModelProfiles(t, h).Revision), http.StatusOK)
	if got := tier(); got.Model != "m2" || got.PipelineKind != assistantwire.RolePipelineStageKindImplement || got.PipelineWorktree == nil ||
		bool(*got.PipelineWorktree) || got.PipelineContract == nil || !got.PipelineContract.Commit {
		t.Fatalf("omitted pipeline defaults were cleared: %+v", got)
	}
	// An explicit edit replaces them; an empty contract clears it.
	put(fmt.Sprintf(`{"revision":%d,"name":"Roles","tiers":{"dev":{"launcher":"claude","pipeline_kind":"design","pipeline_worktree":true,"pipeline_contract":{}}}}`,
		readTestModelProfiles(t, h).Revision), http.StatusOK)
	if got := tier(); got.PipelineKind != assistantwire.RolePipelineStageKindDesign || got.PipelineWorktree == nil || !bool(*got.PipelineWorktree) || got.PipelineContract != nil {
		t.Fatalf("explicit pipeline edit = %+v", got)
	}
}
