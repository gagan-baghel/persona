//go:build !persona_without_health && !persona_core_only

package all

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestStrengthCatalogPageActionsPreserveExerciseAndToolContract(t *testing.T) {
	h, ctx := strengthHost(t)
	h.atlas = true
	s, d := serveHealth(t, h), h.d
	e := createStrengthExercise(t, s, ctx, "stack")
	p := strengthPageState{Page: "strength.exercise", Exercise: e.ID, Days: 30, Metric: "weight"}
	key := "machine_seated_leg_curl"
	if _, err := d.HealthStrengthSetAdd(ctx, []assistantwire.StrengthSet{
		{ID: randomUUID(), ExerciseID: e.ID, At: time.Now().Add(-time.Minute), Weight: 40, Reps: 8},
	}); err != nil {
		t.Fatal(err)
	}
	filter := assistantwire.StrengthSetFilter{Exercise: e.ID}
	history, err := d.HealthStrengthSets(ctx, filter)
	if err != nil || len(history) != 1 {
		t.Fatalf("original history: %+v, %v", history, err)
	}
	open := func(p strengthPageState) strengthPageState {
		return strengthState(t, strengthPageHTTP(t, s, p, "catalog_edit:"+e.ID, nil, 14))
	}
	values := map[string]string{"catalog_key": key}
	stale := open(p)
	strengthPageHTTP(t, s, open(p), "catalog_save", values, 14)
	if _, err := strengthCall(s, ctx, `{"action":"update","id":"`+e.ID+`","setting":"Seat 4"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := strengthCall(s, ctx, `{"action":"update","id":"`+e.ID+`","catalog_key":"barbell_bench_press"}`); err == nil {
		t.Fatal("the strict model tool accepted catalog_key")
	}
	if out, err := strengthCall(s, ctx, `{"action":"find","q":"seat press"}`); err != nil || !strings.Contains(out, e.ID) {
		t.Fatalf("personal alias lookup: %s, %v", out, err)
	}
	res := strengthPageHTTP(t, s, stale, "catalog_save", map[string]string{"catalog_key": "barbell_bench_press"}, 14)
	if res.Toast != i18n.T(i18n.En, "assistant-health_strength.catalog_changed") {
		t.Fatalf("stale edit: %q", res.Toast)
	}
	es, err := d.HealthStrengthExercises(ctx, false)
	if err != nil || len(es) != 1 || es[0].ID != e.ID || es[0].CatalogKey != key || es[0].Setting != "Seat 4" || es[0].WeightRule != "stack" {
		t.Fatalf("stored exercise: %+v, %v", es, err)
	}

	overview := strengthPageState{Page: "strength.overview", Manage: true, Days: 30, Metric: "weight"}
	change := open(overview)
	res = strengthPageHTTP(t, s, change, "catalog_save", map[string]string{"catalog_key": "machine_horizontal_leg_press"}, 14)
	if res.Toast != i18n.T(i18n.En, "assistant-health_strength.catalog_linked") {
		t.Fatalf("change link from overview: %q", res.Toast)
	}
	changed, err := d.HealthStrengthExercises(ctx, false)
	if err != nil || len(changed) != 1 || changed[0].ID != e.ID || changed[0].Equipment != e.Equipment ||
		changed[0].CatalogKey != "machine_horizontal_leg_press" || changed[0].WeightRule != "stack" || changed[0].Setting != "Seat 4" {
		t.Fatalf("relink changed personal exercise data: %+v, %v", changed, err)
	}
	for _, version := range []int{5, 15} {
		detail := strengthPageHTTP(t, s, p, "", nil, version)
		raw, err := json.Marshal(detail.View)
		if err != nil || !strings.Contains(string(raw), "40 kg × 8") ||
			!strings.Contains(string(raw), i18n.T(i18n.En, "assistant-health_strength.catalog_horizontal_leg_press_description")) {
			t.Fatalf("v%d lost the text description or history: %v", version, err)
		}
	}
	res = strengthPageHTTP(t, s, open(overview), "catalog_unlink", nil, 14)
	if res.Toast != i18n.T(i18n.En, "assistant-health_strength.catalog_unlinked") {
		t.Fatalf("remove the link: %q", res.Toast)
	}
	res = strengthPageHTTP(t, s, open(p), "catalog_cancel", nil, 14)
	es, err = d.HealthStrengthExercises(ctx, false)
	if strengthState(t, res).CatalogEdit != nil || err != nil || len(es) != 1 || es[0].CatalogKey != "" || es[0].Setting != "Seat 4" {
		t.Fatalf("cancel should preserve the unlinked exercise: %+v, %v", es, err)
	}
	if after, err := d.HealthStrengthSets(ctx, filter); err != nil || !reflect.DeepEqual(after, history) {
		t.Fatalf("relink or unlink changed history: before %+v, after %+v, %v", history, after, err)
	}
}
