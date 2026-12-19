package tooltelemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The routes are registered once; the skill owner a node is asked about must be the manager's at the time of the request.
func TestInventoryReadsSkillOwnerPerCall(t *testing.T) {
	owner := "assistant"
	var owners []any
	in := NewInventory(
		func(context.Context, string) (assistantwire.Device, bool) {
			return assistantwire.Device{Online: true}, true
		},
		nil,
		func(assistantwire.Device) string { return "/fixture/assistant" },
		nil,
		func(_ context.Context, _, method string, params, out any) error {
			if method != "skills.list" {
				t.Fatalf("unexpected device method %q", method)
			}
			owners = append(owners, params.(map[string]any)["skill_owner"])
			*out.(*assistantskills.Catalog) = assistantskills.Catalog{Version: 1, Skills: []assistantskills.Entry{{ID: "s1", Name: "review"}}}
			return nil
		},
		func(context.Context) assistantwire.Profile { return assistantwire.Profile{MachineID: "computer"} },
		func(context.Context, string, string, map[string]any, i18n.Lang) error { return nil },
		func(context.Context) i18n.Lang { return i18n.Default },
		nil,
		func() string { return owner },
		nil,
	)
	mux := http.NewServeMux()
	in.InventoryRoutes(func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, h) })

	owner = "helper-a"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/skills?machine_id=computer", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant/skills = %d %s", w.Code, w.Body.String())
	}

	owner = "helper-b"
	params := map[string]any{"text": `<persona-context kind="skill" ref="s1">Review</persona-context>` + "\nCheck this", "skill_owner": "forged"}
	if err := in.ValidateSkillSelections(t.Context(), "computer", "", params); err != nil {
		t.Fatalf("ValidateSkillSelections: %v", err)
	}
	if len(owners) != 2 || owners[0] != "helper-a" || owners[1] != "helper-b" || params["skill_owner"] != "helper-b" {
		t.Fatalf("node saw owners %v, selection carries %v; want helper-a then helper-b", owners, params["skill_owner"])
	}
}
