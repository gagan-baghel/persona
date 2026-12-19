package models

import (
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestDirectionPinsPostgres(t *testing.T) {
	r := newOverrideRig(t)
	r.h.leads = map[string]bool{"lead-1": true}
	path := assistantwire.ModelDirectionPinsPath + "/"
	pin := assistantwire.ModelDirectionPinRequest{Provider: "launcher.claude", Model: "claude-pinned", Effort: "high"}

	requireOverrideStatus(t, r.request(http.MethodPut, path+"lead-1", "", "answer", "en", pin), http.StatusForbidden, "")
	requireOverrideStatus(t, r.request(http.MethodPut, path+"not-a-lead", "", "full", "en", pin), http.StatusBadRequest, "")
	requireOverrideStatus(t, r.request(http.MethodPut, path+"lead-1", "", "full", "en",
		assistantwire.ModelDirectionPinRequest{Provider: "launcher.missing"}), http.StatusBadRequest, "")
	requireOverrideStatus(t, r.request(http.MethodPut, path+"lead-1", "", "full", "en",
		map[string]any{"provider": "launcher.claude", "extra": true}), http.StatusBadRequest, "")
	if _, ok := r.c.DirectionModelPin(t.Context(), "lead-1"); ok {
		t.Fatal("a refused PUT left a pin")
	}

	requireOverrideStatus(t, r.request(http.MethodPut, path+"lead-1", "", "full", "en", pin), http.StatusOK, "")
	got, ok := r.c.DirectionModelPin(t.Context(), "lead-1")
	if !ok || got.Provider != "launcher.claude" || got.Model != "claude-pinned" || got.Effort != "high" {
		t.Fatalf("pin = %+v, %v", got, ok)
	}
	list, err := r.c.directionPinList(t.Context())
	if err != nil || len(list.Pins) != 1 || list.Pins[0].DirectionID != "lead-1" {
		t.Fatalf("list = %+v, %v", list, err)
	}

	// Switch all lists the lead as skipped and, with follow_defaults, leaves its own model alone.
	r.put(ModelPicksKey, map[string]ModelPick{"lead-1": {MachineID: "server", Launcher: "claude", Model: "claude-mine", At: time.Unix(10, 0).UTC()}})
	catalog := r.catalog()
	result := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new",
		FollowDefaults: true, DryRun: true, ExpectedRevision: catalog.OverridesRevision}))
	skipped := false
	for _, s := range result.Skipped {
		skipped = skipped || s.Kind == assistantwire.ModelSwitchTargetKindConversation && s.ID == "lead-1" && s.Code == assistantwire.ModelSwitchSkipCodePinnedDirection && s.Reason != ""
	}
	for _, c := range result.Conversations {
		if c.SessionID == "lead-1" {
			t.Fatalf("a pinned lead would follow the defaults: %+v", result)
		}
	}
	if !skipped {
		t.Fatalf("pinned lead not listed: %+v", result.Skipped)
	}

	// A lead no longer a lead: its pin is not applied.
	r.h.leads = nil
	if _, ok := r.c.DirectionModelPin(t.Context(), "lead-1"); ok {
		t.Fatal("pin applied to a conversation that is no longer a lead")
	}
	r.h.leads = map[string]bool{"lead-1": true}

	requireOverrideStatus(t, r.request(http.MethodDelete, path+"lead-1", "", "full", "en", nil), http.StatusOK, "")
	if _, ok := r.c.DirectionModelPin(t.Context(), "lead-1"); ok {
		t.Fatal("pin survived DELETE")
	}
	requireOverrideStatus(t, r.request(http.MethodDelete, path+"lead-1", "", "full", "en", nil), http.StatusOK, "")
}
