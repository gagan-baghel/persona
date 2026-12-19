//go:build !persona_without_health && !persona_core_only

package all

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modules/health/intaketest"
)

func intakePageHTTP(s *healthService, action string, values map[string]string, state string, version int, role string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(wire.UIRequest{Context: &wire.UIContext{Locale: "en", UIVersion: version}, State: state, Action: action, Values: values})
	return intakeHTTP(s, "POST", "/api/v1/assistant/health/intake/ui?space=health", string(body), role)
}

func intakePageResult(t *testing.T, w *httptest.ResponseRecorder) wire.ActionResult {
	t.Helper()
	var res wire.ActionResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.View == nil {
		t.Fatalf("page: %d %s", w.Code, w.Body)
	}
	if err := wire.CheckView(res.View); err != nil {
		t.Fatal(err)
	}
	return res
}

// Keep the full returned page state when sending the next action, including draft timestamps.
type strengthPageState struct {
	Page        string  `json:"page"`
	HomeLayout  string  `json:"home_layout,omitempty"`
	Exercise    string  `json:"exercise,omitempty"`
	Metric      string  `json:"metric,omitempty"`
	Days        int     `json:"days,omitempty"`
	Manage      bool    `json:"manage,omitempty"`
	Field       string  `json:"field,omitempty"`
	EditValue   *string `json:"edit_value,omitempty"`
	CatalogEdit *string `json:"catalog_edit,omitempty"`
	Draft       string  `json:"draft,omitempty"`
	Rev         int64   `json:"rev,omitempty"`
	Work        []struct {
		Exercise string     `json:"exercise"`
		Weight   *float64   `json:"weight"`
		Reps     int        `json:"reps"`
		Warmup   bool       `json:"warmup,omitempty"`
		At       *time.Time `json:"at,omitempty"`
	} `json:"work,omitempty"`
}

func strengthPageHTTP(t *testing.T, s *healthService, p strengthPageState, action string, values map[string]string, version int) wire.ActionResult {
	t.Helper()
	raw, _ := json.Marshal(p)
	return intakePageResult(t, intakePageHTTP(s, action, values, string(raw), version, "full"))
}

func strengthState(t *testing.T, r wire.ActionResult) strengthPageState {
	t.Helper()
	var p strengthPageState
	if err := json.Unmarshal([]byte(r.View.State), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStrengthPagesUndoScopeAndDeleteConfirmation(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	e := createStrengthExercise(t, s, ctx, "stack")
	other := e
	other.ID = randomUUID()
	other.Name = "Row"
	if _, _, err := d.HealthStrengthExerciseSave(ctx, other); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sets, err := d.HealthStrengthSetAdd(ctx, []assistantwire.StrengthSet{{ID: randomUUID(), ExerciseID: e.ID, Weight: 40, Reps: 10, At: now}, {ID: randomUUID(), ExerciseID: e.ID, Weight: 50, Reps: 8, At: now.AddDate(0, 0, -100)}, {ID: randomUUID(), ExerciseID: other.ID, Weight: 20, Reps: 12, At: now}})
	if err != nil {
		t.Fatal(err)
	}
	p := strengthPageState{Page: "strength.exercise", Exercise: e.ID, Days: 30, Metric: "weight"}
	for _, id := range []string{sets[1].ID, sets[2].ID} {
		strengthPageHTTP(t, s, p, "undo:"+id, nil, 11)
	}
	rows, _ := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{})
	if len(rows) != 3 {
		t.Fatal("forged undo removed another page's set")
	}
	strengthPageHTTP(t, s, p, "undo:"+sets[0].ID, nil, 1)
	rows, _ = d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{})
	if len(rows) != 2 {
		t.Fatal("listed undo failed")
	}
	p = strengthPageState{Page: "strength.overview", Days: 30, Metric: "weight", Manage: true}
	res := strengthPageHTTP(t, s, p, "", nil, 11)
	confirmed := false
	for _, sec := range res.View.Sections {
		for _, v := range sec.Items {
			if v.Action != nil && v.Action.ID == "delete:"+e.ID {
				confirmed = v.Role == "destructive" && strings.Contains(v.Action.Confirm, e.Name) && strings.Contains(v.Action.Confirm, "1")
			}
		}
	}
	if !confirmed {
		t.Fatal("delete does not name exercise and its active sets")
	}
	strengthPageHTTP(t, s, p, "delete:"+e.ID, nil, 11)
	rows, _ = d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{Exercise: e.ID})
	if len(rows) != 0 {
		t.Fatal("delete kept active sets")
	}
	all, _ := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{Exercise: other.ID})
	if len(all) != 1 {
		t.Fatal("delete touched another exercise")
	}
}

func TestStrengthEditPageWorkingCopyCardSyncAndStale(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	e := createStrengthExercise(t, s, ctx, "stack")
	out, err := strengthCall(s, ctx, fmt.Sprintf(`{"action":"draft","sets":[{"exercise":%q,"weight":40,"reps":10}]}`, e.ID))
	if err != nil {
		t.Fatal(err)
	}
	var ids struct{ Draft, Card string }
	json.Unmarshal([]byte(out), &ids)
	p := strengthPageState{Page: "strength.edit", Draft: ids.Draft, Days: 30, Metric: "weight", Rev: 1}
	res := strengthPageHTTP(t, s, p, "set:0", map[string]string{"weight_0": "42.5", "reps_0": "9", "warmup_0": "true"}, 11)
	p = strengthState(t, res)
	res = strengthPageHTTP(t, s, p, "add", nil, 11)
	p = strengthState(t, res)
	if len(p.Work) != 2 || *p.Work[0].Weight != 42.5 {
		t.Fatal("working copy lost")
	}
	card, _ := d.AssistantView(ctx, "training", ids.Card)
	if card.Version != 1 {
		t.Fatal("unsaved edit changed card")
	}
	res = strengthPageHTTP(t, s, p, "remove:1", nil, 11)
	p = strengthState(t, res)
	res = strengthPageHTTP(t, s, p, "save", nil, 11)
	if !res.Pop {
		t.Fatal("save did not pop")
	}
	saved, _ := d.HealthStrengthDraft(ctx, ids.Draft)
	card, _ = d.AssistantView(ctx, "training", ids.Card)
	if saved.Revision != 2 || card.Version != 2 || !strings.Contains(string(card.View), "42.5 kg × 9") {
		t.Fatal("draft/card not synchronized", saved, string(card.View))
	}
	rows, _ := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{})
	if len(rows) != 0 {
		t.Fatal("edit confirmed sets")
	}
	stale := strengthPageHTTP(t, s, p, "save", nil, 11)
	if stale.Toast == "" || stale.Pop || strengthState(t, stale).Rev != 2 {
		t.Fatal("stale revision overwrote draft")
	}
	legacy := strengthPageHTTP(t, s, p, "", nil, 5)
	raw, _ := json.Marshal(legacy)
	if !strings.Contains(string(raw), "Update the app") || strings.Contains(string(raw), `"control"`) {
		t.Fatal("old app got controls")
	}
	if _, err = s.CardAction(ctx, assistantwire.HealthCardAction{Conversation: "training", Key: ids.Card, Version: 2, Action: "discard", ClientMsgID: "discard", Declared: true}); err != nil {
		t.Fatal(err)
	}
	settled := strengthPageHTTP(t, s, p, "", nil, 11)
	raw, _ = json.Marshal(settled)
	if !strings.Contains(string(raw), "discarded") || strings.Contains(string(raw), `"control"`) {
		t.Fatal("settled draft editable")
	}
}

func TestStrengthPagesLanguagesVersionsAndStates(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	e := createStrengthExercise(t, s, ctx, "stack")
	now := time.Now()
	d.HealthStrengthSetAdd(ctx, []assistantwire.StrengthSet{{ID: randomUUID(), ExerciseID: e.ID, Weight: 40, Reps: 10, At: now}})
	out, err := strengthCall(s, ctx, fmt.Sprintf(`{"action":"draft","sets":[{"exercise":%q,"weight":40,"reps":10},{"exercise":%q,"weight":35,"reps":12}]}`, e.ID, e.ID))
	if err != nil {
		t.Fatal(err)
	}
	var ids struct{ Draft string }
	json.Unmarshal([]byte(out), &ids)
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		for _, version := range []int{1, 5, 6, 11} {
			for _, page := range []string{"strength.home", "strength.overview", "strength.exercise", "strength.edit"} {
				p := strengthPageState{Page: page, Exercise: e.ID, Draft: ids.Draft, Days: 30, Metric: "weight"}
				raw, _ := json.Marshal(p)
				body, _ := json.Marshal(wire.UIRequest{State: string(raw), Context: &wire.UIContext{Locale: lang, UIVersion: version}})
				res := intakePageResult(t, intakeHTTP(s, "POST", "/api/v1/assistant/health/intake/ui", string(body), "full"))
				b, _ := json.Marshal(res)
				if strings.Contains(string(b), "assistant-health_strength.") {
					t.Fatal("missing localization", string(b))
				}
			}
		}
	}
	// The page remains readable after removing the item; existing data is retained.
	if err := d.PutSetting(ctx, "health.items", intaketest.ItemsSetting{Items: []string{}, Revision: 2}); err != nil {
		t.Fatal(err)
	}
	strengthPageHTTP(t, s, strengthPageState{Page: "strength.overview", Days: 30, Metric: "weight"}, "", nil, 11)
}

func TestStrengthPageManageChoiceCancelAndPagination(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	e := createStrengthExercise(t, s, ctx, "stack")
	p := strengthPageState{Page: "strength.overview", Manage: true, Days: 30, Metric: "weight"}
	for _, edit := range []struct{ field, value string }{{"rename", "Machine press"}, {"setting", "Seat 3"}, {"rule", "per_hand"}} {
		res := strengthPageHTTP(t, s, p, edit.field+":"+e.ID, nil, 11)
		strengthPageHTTP(t, s, strengthState(t, res), "update", map[string]string{"value": edit.value}, 11)
	}
	es, err := d.HealthStrengthExercises(ctx, false)
	if err != nil || len(es) != 1 || es[0].Name != "Machine press" || es[0].Setting != "Seat 3" || es[0].WeightRule != "per_hand" {
		t.Fatal(es, err)
	}
	other := e
	other.ID = randomUUID()
	other.Name = "Row"
	if _, _, err = d.HealthStrengthExerciseSave(ctx, other); err != nil {
		t.Fatal(err)
	}
	out, err := strengthCall(s, ctx, fmt.Sprintf(`{"action":"draft","sets":[{"exercise":%q,"weight":40,"reps":10}]}`, e.ID))
	if err != nil {
		t.Fatal(err)
	}
	var ids struct{ Draft string }
	if err = json.Unmarshal([]byte(out), &ids); err != nil {
		t.Fatal(err)
	}
	p = strengthPageState{Page: "strength.edit", Draft: ids.Draft, Rev: 1, Days: 30, Metric: "weight"}
	res := strengthPageHTTP(t, s, p, "cancel", nil, 11)
	if !res.Pop {
		t.Fatal("cancel did not pop")
	}
	draft, _ := d.HealthStrengthDraft(ctx, ids.Draft)
	if draft.Revision != 1 {
		t.Fatal("cancel wrote draft")
	}
	// Save includes the latest local control values even before their debounce fires.
	res = strengthPageHTTP(t, s, p, "save", map[string]string{"exercise_0": other.ID, "weight_0": "52.5", "reps_0": "8", "warmup_0": "true"}, 11)
	if !res.Pop {
		t.Fatal("choice save did not pop")
	}
	draft, _ = d.HealthStrengthDraft(ctx, ids.Draft)
	if !strings.Contains(string(draft.Body), other.ID) {
		t.Fatal("exercise choice not saved")
	}
	var body struct {
		Sets []struct {
			Weight float64
			Reps   int
			Warmup bool
		}
	}
	if err = json.Unmarshal(draft.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Sets[0].Weight != 52.5 || body.Sets[0].Reps != 8 || !body.Sets[0].Warmup {
		t.Fatal("save lost pending control values", string(draft.Body))
	}
}
