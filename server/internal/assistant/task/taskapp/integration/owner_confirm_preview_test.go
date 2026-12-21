package integration_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A plan task whose role's launcher is a shell wrapper of Claude Code (nothing proves the agent it runs) previews as
// unverified. The owner may confirm it at the permission the plan itself asks for, without editing the task first:
// the preview names that permission as requested and offers the confirmation, and the confirmed start runs in it.
func TestUnverifiedWrapperRowIsOwnerConfirmableAtThePlansPermission(t *testing.T) {
	hub := newPermTestHub(proto.Launcher{Name: "cc-wrap", Source: "zshrc"})
	hub.devices[1].Engine = proto.EngineHerdr
	svc, database := setupPermService(t, hub)
	profile := models.ModelProfiles{Profiles: []models.ModelProfile{{
		ID: "work", Name: "Work", DefaultRole: "dev", Tiers: map[string]models.ModelTier{"dev": {Launcher: "cc-wrap"}},
	}}}
	if err := database.PutSetting(t.Context(), models.ModelProfilesKey, profile); err != nil {
		t.Fatal(err)
	}
	if err := database.PutSetting(t.Context(), models.ModelProfileStateKey, models.ModelProfileState{Active: "work"}); err != nil {
		t.Fatal(err)
	}
	planID := createPlanID(t, svc, []map[string]any{
		{"title": "Prices", "prompt": "Fix prices", "machine": "box", "cwd": "/code/app", "tier": "dev", "permission": proto.ModeBypass},
	})
	var review w.PlanPermissionReview
	raw := permHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+planID+"/permission-preview", map[string]any{}, "", http.StatusOK)
	if err := json.Unmarshal(raw, &review); err != nil {
		t.Fatal(err)
	}
	if p := review.Permissions[0]; p.Reason != "unverified" || p.Requested != proto.ModeBypass || !p.OwnerConfirmable ||
		p.Agent != "claude" || p.Launcher != "cc-wrap" || p.RoleLabel != "dev" {
		t.Fatalf("the wrapper's row is not offered for the owner's confirmation at the plan's permission: %+v", p)
	}
	permHTTP(t, svc, http.MethodPost, "/api/v1/task-plans/"+planID+"/permission-start", map[string]any{
		"permissions": review.Permissions, "confirm_unverified": []int{0},
	}, "", http.StatusOK)
	waitWorkspaceCond(t, "confirmed start", func() bool { return len(hub.startedList()) == 1 })
	if got := hub.startedList()[0]; got["permission_mode"] != proto.ModeBypass || got["launcher"] != "cc-wrap" {
		t.Fatalf("the confirmed start = %+v", got)
	}
}
