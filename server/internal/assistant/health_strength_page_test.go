//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestHealthStrengthPageCoreFitsAndModuleAbsent(t *testing.T) {
	s, f, d, _, key := strengthCardHarness(t)
	draft := strings.TrimPrefix(key, "health-strength-")
	for _, version := range []int{1, 5, 6, 11} {
		for _, page := range []string{"strength.edit", "strength.overview", "strength.home"} {
			raw, _ := json.Marshal(map[string]any{"page": page, "draft": draft})
			res := intakePageResult(t, intakePageHTTP(s, "", "", nil, string(raw), version, "full"))
			b, _ := json.Marshal(res.View)
			if version < 6 && strings.Contains(string(b), `"control"`) {
				t.Fatal("old app got controls")
			}
		}
	}
	off := New(Options{Hub: f, Store: func() Store { return d }, ModulesOff: []string{"health"}})
	if w := intakePageHTTP(off, "", "", nil, `{"page":"strength.overview"}`, 11, "full"); w.Code != 404 {
		t.Fatal("absent module served page", w.Code)
	}
	r := httptest.NewRequest(http.MethodGet, assistantwire.HealthCatalogMediaPrefix+"synthetic-token", nil)
	r.Header.Set(assistantwire.RoleHeader, "full")
	r.Header.Set(assistantwire.HealthCatalogHeader, "1")
	w := httptest.NewRecorder()
	off.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("absent module served media: %d", w.Code)
	}
}

func TestHealthStrengthHomeChartFitsVersions(t *testing.T) {
	s, _, _, _, _ := strengthCardHarness(t)
	for _, version := range []int{1, 2, 5, 6, 11} {
		res := intakePageResult(t, intakePageHTTP(s, "", "", nil, `{"page":"strength.home"}`, version, "full"))
		charts := 0
		for _, section := range res.View.Sections {
			for _, item := range section.Items {
				if item.Type == "chart" {
					charts++
					if item.Kind != "bar" || len(item.Series) != 1 || len(item.Series[0].Points) != 7 {
						t.Fatalf("v%d: invalid recent-days chart: %+v", version, item)
					}
				}
			}
		}
		if version == 1 && charts != 0 || version >= 2 && charts != 1 {
			t.Fatalf("v%d: got %d charts after fitting", version, charts)
		}
	}
}

func TestHealthStrengthCatalogFitsOldClientsAndFollowsModule(t *testing.T) {
	s, f, d, _, _ := strengthCardHarness(t)
	ctx := t.Context()
	id := "00000000-0000-4000-8000-" + randomHex(6)
	e := assistantwire.StrengthExercise{ID: id, Name: "Incline press " + randomHex(4), Setting: "Seat 4"}
	if _, _, err := d.HealthStrengthExerciseSave(ctx, e); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour)
	if _, err := d.HealthStrengthSetAdd(ctx, []assistantwire.StrengthSet{{
		ID: "00000000-0000-4000-8000-" + randomHex(6), ExerciseID: id, Weight: 40, Reps: 8, At: now,
	}}); err != nil {
		t.Fatal(err)
	}
	state := `{"page":"strength.exercise","exercise":"` + id + `"}`
	const path = "/api/v1/assistant"
	manager := s.managerIdentity()
	get, v := permissionSettingsRequest(t, s, http.MethodGet, path, manager, "full", "")
	if get.Code != http.StatusOK || v.HealthStrengthAtlas == nil || *v.HealthStrengthAtlas {
		t.Fatalf("initial atlas setting: %d / %v", get.Code, v.HealthStrengthAtlas)
	}
	enable := `{"health_strength_atlas":true,"expected_health_strength_atlas":false}`
	for _, tc := range []struct {
		manager, role, body string
		status              int
	}{
		{manager, "readonly", enable, http.StatusForbidden},
		{"another-manager", "full", enable, http.StatusForbidden},
		{"", "full", enable, http.StatusBadRequest},
		{manager, "full", `{"health_strength_atlas":true,"expected_health_strength_atlas":true}`, http.StatusConflict},
	} {
		w, _ := permissionSettingsRequest(t, s, http.MethodPut, path, tc.manager, tc.role, tc.body)
		if w.Code != tc.status {
			t.Fatalf("atlas settings write got %d want %d: %s", w.Code, tc.status, w.Body.String())
		}
	}
	pages := []string{`{"page":"strength.home"}`, `{"page":"strength.overview","manage":true}`, state}
	beforeViews := make(map[string]string, len(pages))
	for _, page := range pages {
		before := intakePageHTTP(s, "", "", nil, page, 14, "full")
		raw := before.Body.String()
		if before.Code != http.StatusOK || strings.Contains(raw, `"type":"diagram"`) || strings.Contains(raw, "catalog_edit:") {
			t.Fatalf("default page exposes the atlas: %d", before.Code)
		}
		beforeViews[page] = raw
	}
	w, v := permissionSettingsRequest(t, s, http.MethodPut, path, manager, "full", enable)
	if w.Code != http.StatusOK || v.HealthStrengthAtlas == nil || !*v.HealthStrengthAtlas {
		t.Fatalf("could not enable atlas: %d %s", w.Code, w.Body.String())
	}
	f.mu.Lock()
	events := slices.Clone(f.events)
	f.mu.Unlock()
	if !slices.Contains(events, assistantwire.CapabilityHealthStrength) || !slices.Contains(events, string(assistantwire.SettingsChangedEventType)) {
		t.Fatalf("expected the existing strength and settings refresh events: %v", events)
	}
	editor := intakePageResult(t, intakePageHTTP(s, "", "catalog_edit:"+id, nil, state, 14, "full"))
	values := map[string]string{"catalog_key": "machine_incline_chest_press"}
	linked := intakePageResult(t, intakePageHTTP(s, "", "catalog_save", values, editor.View.State, 14, "full"))
	if linked.View == nil || linked.Toast == "" {
		t.Fatalf("link action result: %+v", linked)
	}
	for _, version := range []int{1, 5, 13, 14, 15} {
		for _, page := range []string{state, `{"page":"strength.home"}`} {
			res := intakePageResult(t, intakePageHTTP(s, "", "", nil, page, version, "full"))
			raw, err := json.Marshal(res.View)
			text := string(raw)
			if err != nil || strings.Contains(text, `"type":"diagram"`) != (version >= 14) ||
				!strings.Contains(text, "Front and back muscle map") || !strings.Contains(text, "Primary muscles") {
				t.Fatalf("v%d: missing map or fallback text for %s, err %v", version, page, err)
			}
			if page == state && (!strings.Contains(text, "Seat 4") || !strings.Contains(text, "40 kg × 8")) {
				t.Fatalf("v%d: lost the personal settings or set history", version)
			}
		}
	}
	w, v = permissionSettingsRequest(t, s, http.MethodPut, path, manager, "full",
		`{"health_strength_atlas":false,"expected_health_strength_atlas":true}`)
	if w.Code != http.StatusOK || v.HealthStrengthAtlas == nil || *v.HealthStrengthAtlas {
		t.Fatalf("could not disable atlas: %d %s", w.Code, w.Body.String())
	}
	for _, page := range pages {
		after := intakePageHTTP(s, "", "", nil, page, 14, "full")
		if after.Code != http.StatusOK || after.Body.String() != beforeViews[page] {
			t.Fatalf("disabling atlas did not restore the original view for %s", page)
		}
	}
	for _, action := range []string{"catalog_edit:" + id, "catalog_save", "catalog_unlink"} {
		w := intakePageHTTP(s, "", action, values, editor.View.State, 14, "full")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("disabled atlas served %q: %d", action, w.Code)
		}
	}
	es, err := d.HealthStrengthExercises(ctx, false)
	if err != nil || !slices.ContainsFunc(es, func(e assistantwire.StrengthExercise) bool {
		return e.ID == id && e.CatalogKey == "machine_incline_chest_press" && e.Setting == "Seat 4"
	}) {
		t.Fatalf("disabling the atlas lost the link or settings: %v", err)
	}
	off := New(Options{Hub: f, Store: func() Store { return d }, ModulesOff: []string{"health"}})
	if w, _ := permissionSettingsRequest(t, off, http.MethodGet, path, off.managerIdentity(), "full", ""); w.Code != http.StatusOK ||
		strings.Contains(w.Body.String(), "health_strength_atlas") {
		t.Fatal("removed module still exposes atlas settings")
	}
	for _, action := range []string{"", "catalog_edit:" + id, "catalog_save", "catalog_unlink"} {
		w := intakePageHTTP(off, "", action, values, editor.View.State, 14, "full")
		if w.Code != http.StatusNotFound {
			t.Fatalf("disabled Health served %q: %d", action, w.Code)
		}
	}
	if w, v := permissionSettingsRequest(t, s, http.MethodPut, path, manager, "full", enable); w.Code != http.StatusOK ||
		v.HealthStrengthAtlas == nil || !*v.HealthStrengthAtlas {
		t.Fatal("could not turn the trial back on")
	}
	if w := intakePageHTTP(s, "", "", nil, state, 14, "full"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Machine incline chest press") {
		t.Fatal("re-enabling the trial did not restore the stored link")
	}
}
