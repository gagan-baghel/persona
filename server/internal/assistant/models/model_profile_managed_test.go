package models

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestModelProfileSaveEventRecordsActualWebDiffNotLiveDrift(t *testing.T) {
	s, _, st := managedProfileServiceM8(t)
	storeProfiles(t, st, ModelProfile{ID: "performance", Name: "Performance",
		Purposes:  map[string]assistantwire.ModelBinding{"assistant": {Provider: "launcher.gw", Model: "stored-old"}},
		Launchers: map[string]LauncherModels{"gw": {SmallModel: ProfileValue("old-small")}},
		Tiers:     map[string]ModelTier{"dev": {Launcher: "gw", Model: "old-tier"}}})
	body := `{"revision":1,"name":"Performance","purposes":{"assistant":{"provider":"launcher.gw","model":"stored-new"}},"launchers":{"gw":{"small_model":"new-small"}},"tiers":{"dev":{"launcher":"gw","model":"new-tier"}}}`
	response := request(s, http.MethodPut, "/api/v1/model-profiles/performance", body)
	if response.Code != http.StatusOK {
		t.Fatalf("web save: %d %s", response.Code, response.Body)
	}
	state, err := s.ReadModelProfileState(context.Background())
	if err != nil || len(state.Events) != 1 {
		t.Fatalf("events: %+v %v", state.Events, err)
	}
	want := []string{"purposes.assistant", "launchers.gw.small_model", "tiers.dev"}
	if event := state.Events[0]; event.Action != "save" || !slices.Equal(event.Changed, want) || event.By.Kind != "hub" {
		t.Fatalf("save event: %+v, want changed %v", event, want)
	}
	p := managedProfileM8(t, s, "performance")
	if p.Purposes["assistant"].Model != "stored-new" || !slices.Contains(p.Changes, "assistant") {
		t.Fatalf("saved value and independent live drift should coexist: %+v", p)
	}
	// Older readers that do not know changed still decode the event normally.
	var oldReader struct {
		Action string `json:"action"`
		To     string `json:"to"`
	}
	if raw := managedJSONM8(t, state.Events[0]); json.Unmarshal([]byte(raw), &oldReader) != nil || oldReader.Action != "save" || oldReader.To != "performance" {
		t.Fatalf("old reader compatibility: %s", raw)
	}
}
