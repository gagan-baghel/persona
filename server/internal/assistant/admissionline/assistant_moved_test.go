package admissionline_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/admissionline"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// A negative line is refused before approval; zero explicitly turns the direction line off.
func TestAdmissionSettingDirectionCapZeroAndNegative(t *testing.T) {
	zero := 0
	if err := admissionline.ValidateSettings(assistantwire.AdmissionSettings{DirectionCap: &zero}); err != nil {
		t.Fatalf("direction_cap 0 must be accepted as unlimited: %v", err)
	}
	negative := -1
	if err := admissionline.ValidateSettings(assistantwire.AdmissionSettings{DirectionCap: &negative}); err == nil ||
		!strings.Contains(err.Error(), "non-negative") {
		t.Fatalf("a negative direction_cap must be refused, got %v", err)
	}
}

// The approval card names the swap line when the setting changes it, for every computer and for one computer.
func TestAdmissionChangeCardSwapLine(t *testing.T) {
	var was, now assistantwire.AdmissionSettings
	_ = json.Unmarshal([]byte(`{}`), &was)
	if err := json.Unmarshal([]byte(`{"max_swap_percent":90,"machines":{"laptop":{"max_swap_percent":70}}}`), &now); err != nil {
		t.Fatal(err)
	}
	got := strings.Split(admissionline.ChangeCard(i18n.Lang("en"), was, now, ""), "\n")
	want := []string{
		"Execution Agent admission gate:",
		"- Swap in use that stops new Agents, every computer: 80% (default) → 90%",
		"- Swap in use that stops new Agents, laptop: 80% (default) → 70%",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("card:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The launcher group the tests configure: the tasks' launcher "work" and a second member "work-2" share one budget of
// two running tasks; "free" is a launcher outside every group.
var testPool = models.LauncherGroup{Name: "pool", Launchers: []string{"work", "work-2"}, Cap: 2}

// The setting refuses groups that could not be applied as written.
func TestAdmissionLauncherGroupValidation(t *testing.T) {
	ok := assistantwire.AdmissionSettings{LauncherGroups: []models.LauncherGroup{testPool, {Name: "other", Launchers: []string{"free"}, Cap: 1}}}
	if err := admissionline.ValidateSettings(ok); err != nil {
		t.Fatalf("valid groups refused: %v", err)
	}
	for name, groups := range map[string][]models.LauncherGroup{
		"no name":         {{Launchers: []string{"work"}, Cap: 1}},
		"no launcher":     {{Name: "pool", Cap: 1}},
		"empty launcher":  {{Name: "pool", Launchers: []string{" "}, Cap: 1}},
		"zero cap":        {{Name: "pool", Launchers: []string{"work"}}},
		"negative cap":    {{Name: "pool", Launchers: []string{"work"}, Cap: -1}},
		"duplicate name":  {{Name: "pool", Launchers: []string{"a"}, Cap: 1}, {Name: "pool", Launchers: []string{"b"}, Cap: 1}},
		"launcher in two": {{Name: "one", Launchers: []string{"work"}, Cap: 1}, {Name: "two", Launchers: []string{"work"}, Cap: 1}},
	} {
		if err := admissionline.ValidateSettings(assistantwire.AdmissionSettings{LauncherGroups: groups}); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}
	var decoded assistantwire.AdmissionSettings
	if err := json.Unmarshal([]byte(`{"launcher_groups":[{"name":"pool","launchers":["work","work-2"],"cap":2}]}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if g, found := models.LauncherGroupOf(decoded.LauncherGroups, "work-2"); !found || g.Name != "pool" || g.Cap != 2 {
		t.Fatalf("the documented JSON must resolve: %+v %v", g, found)
	}
}

func TestGatewayQuotaPoolSettingValidation(t *testing.T) {
	valid := models.GatewayQuotaPool{Source: "test.gateway_1", Provider: "claude"}
	for _, item := range []struct {
		binding models.GatewayQuotaPool
		ok      bool
	}{
		{valid, true}, {models.GatewayQuotaPool{Source: valid.Source}, false},
		{models.GatewayQuotaPool{Source: "https://gateway.example.test", Provider: "claude"}, false},
		{models.GatewayQuotaPool{Source: valid.Source, Provider: "unknown"}, false},
	} {
		group := testPool
		group.QuotaPool = &item.binding
		cfg := assistantwire.AdmissionSettings{LauncherGroups: []models.LauncherGroup{group}}
		if err := admissionline.ValidateSettings(cfg); (err == nil) != item.ok {
			t.Fatalf("binding %+v validity = %v", item.binding, err)
		}
		if item.ok {
			raw, err := json.Marshal(cfg)
			if err != nil || !strings.Contains(string(raw), "\"quota_pool\"") {
				t.Fatalf("the explicit binding needs to be saved: %s, %v", raw, err)
			}
		}
	}
}
