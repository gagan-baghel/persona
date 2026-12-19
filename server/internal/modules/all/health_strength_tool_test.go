//go:build !persona_without_health && !persona_core_only

package all

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modules/health/intaketest"
)

func strengthHost(t *testing.T) (*healthTestHost, context.Context) {
	t.Helper()
	ctx := i18n.With(t.Context(), i18n.En)
	d := healthDB(t)
	if err := d.PutSetting(ctx, "health.items", intaketest.ItemsSetting{Items: []string{"strength"}, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	return newHealthHost(t, d), ctx
}

func strengthHarness(t *testing.T) (*healthService, *db.DB, context.Context) {
	t.Helper()
	h, ctx := strengthHost(t)
	return serveHealth(t, h), h.d, ctx
}

func strengthCall(s *healthService, ctx context.Context, args string) (string, error) {
	return s.Tool(ctx, assistantwire.HealthToolCall{Name: assistantwire.CapabilityHealthStrength, Machine: "computer", Session: "training", Args: json.RawMessage(args)})
}

func createStrengthExercise(t *testing.T, s *healthService, ctx context.Context, rule string) assistantwire.StrengthExercise {
	t.Helper()
	args := `{"action":"create","name":"Press","aliases":["Seat press"],"equipment":"machine"}`
	if rule != "" {
		args = `{"action":"create","name":"Press","aliases":["Seat press"],"equipment":"machine","weight_rule":"` + rule + `"}`
	}
	out, err := strengthCall(s, ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	var e assistantwire.StrengthExercise
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestStrengthToolActionsAndValidation(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	e := createStrengthExercise(t, s, ctx, "")
	if _, err := strengthCall(s, ctx, `{"action":"create","name":"Press"}`); err == nil || !strings.Contains(err.Error(), e.ID) {
		t.Fatal("duplicate name lost matching id", err)
	}
	setArgs := `[{"exercise":"` + e.ID + `","weight":40,"reps":10}]`
	if _, err := strengthCall(s, ctx, `{"action":"log","sets":`+setArgs+`}`); err == nil || !strings.Contains(err.Error(), "weight_rule") {
		t.Fatal("missing rule accepted", err)
	}
	if _, err := strengthCall(s, ctx, `{"action":"update","id":"`+e.ID+`","name":"Machine press","weight_rule":"stack","aliases":["Pec press"],"primary":["chest"],"secondary":["triceps"],"setting":"Seat 3"}`); err != nil {
		t.Fatal(err)
	}
	out, err := strengthCall(s, ctx, `{"action":"find","q":"  PEC   PRESS "}`)
	if err != nil || !strings.Contains(out, "Machine press") || !strings.Contains(out, "Seat press") {
		t.Fatal(out, err)
	}
	out, err = strengthCall(s, ctx, `{"action":"log","sets":`+setArgs+`}`)
	if err != nil {
		t.Fatal(err)
	}
	var rows []assistantwire.StrengthSet
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 {
		t.Fatal(out, err)
	}
	out, err = strengthCall(s, ctx, `{"action":"history","id":"`+strings.ToUpper(e.ID)+`"}`)
	if err != nil || !strings.Contains(out, rows[0].ID) {
		t.Fatal(out, err)
	}
	out, err = strengthCall(s, ctx, `{"action":"find"}`)
	if err != nil || !strings.Contains(out, `"weight":40`) || !strings.Contains(out, `"e1rm":`) {
		t.Fatal(out, err)
	}
	for range 2 {
		if _, err := strengthCall(s, ctx, `{"action":"undo","id":"`+rows[0].ID+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{})
	if err != nil || len(saved) != 0 {
		t.Fatal(saved, err)
	}
	for _, bad := range []string{`{"action":"update","id":"` + e.ID + `","weight_rule":""}`, `{"action":"unknown"}`, `{"action":"find","days":1}`, `{"action":"create","name":""}`, `{"action":"log","sets":[]}`, `{"action":"history","id":"bad"}`, `{"action":"history","id":"` + e.ID + `","days":0}`, `{"action":"find","q":null}`, `{"action":"log","sets":[{"exercise":"` + e.ID + `","weight":1.234,"reps":1}]}`, `{"action":"log","sets":[{"exercise":"` + e.ID + `","weight":1,"reps":0}]}`, `{"action":"log","sets":[{"exercise":"` + e.ID + `","weight":1,"reps":1,"extra":1}]}`, `{"action":"find"} {}`} {
		if _, err := strengthCall(s, ctx, bad); err == nil {
			t.Errorf("accepted invalid tool arguments %s", bad)
		}
	}
}

func TestStrengthToolItemGateAndDraftIsolation(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	e := createStrengthExercise(t, s, ctx, "stack")
	if err := d.PutSetting(ctx, "health.items", intaketest.ItemsSetting{Items: []string{}, Revision: 2}); err != nil {
		t.Fatal(err)
	}
	out, err := strengthCall(s, ctx, `{"action":"create","name":"Hidden"}`)
	if err != nil || !strings.Contains(out, "ask_user") {
		t.Fatal(out, err)
	}
	for _, args := range []string{`{"action":"find"}`, `{"action":"history","id":"` + e.ID + `"}`} {
		if _, err := strengthCall(s, ctx, args); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Tool(ctx, assistantwire.HealthToolCall{Name: assistantwire.CapabilityHealthIntake, Args: json.RawMessage(`{"action":"add_item","item":"strength"}`)}); err != nil {
		t.Fatal(err)
	}
	out, err = strengthCall(s, ctx, `{"action":"draft","plan":true,"sets":[{"exercise":"`+e.ID+`","weight":40,"reps":10},{"exercise":"`+e.ID+`","weight":35,"reps":12,"warmup":true}]}`)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Draft, Card string }
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	draft, err := d.HealthStrengthDraft(ctx, result.Draft)
	if err != nil || draft == nil || draft.Kind != "plan" || draft.PlanDay == nil {
		t.Fatal(draft, err)
	}
	sets, err := d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{})
	if err != nil || len(sets) != 0 {
		t.Fatal("draft leaked sets", sets, err)
	}
	if out, err := strengthCall(s, ctx, `{"action":"show","id":"`+draft.ID+`"}`); err != nil || !strings.Contains(out, result.Card) {
		t.Fatal(out, err)
	}
	if err := d.PutSetting(ctx, "health.items", intaketest.ItemsSetting{Items: []string{}, Revision: 3}); err != nil {
		t.Fatal(err)
	}
	res, err := s.CardAction(ctx, assistantwire.HealthCardAction{Conversation: draft.Conversation, Key: draft.CardID, Version: 1, Action: "save", ClientMsgID: "click", Declared: true})
	if err != nil || res.Outcome != "done" {
		t.Fatal(res, err)
	}
	sets, err = d.HealthStrengthSets(ctx, assistantwire.StrengthSetFilter{})
	if err != nil || len(sets) != 2 {
		t.Fatal(sets, err)
	}
}

func TestStrengthDraftEditMoveDiscardAndReceipts(t *testing.T) {
	s, d, ctx := strengthHarness(t)
	e := createStrengthExercise(t, s, ctx, "stack")
	raw := `{"action":"draft","sets":[{"exercise":"` + e.ID + `","weight":40,"reps":10}]}`
	out, err := strengthCall(s, ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	var res struct{ Draft, Card string }
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	editor := strengthPageState{Page: "strength.edit", Draft: res.Draft, Rev: 1}
	values := map[string]string{"weight_0": "35", "reps_0": "12"}
	if !strengthPageHTTP(t, s, editor, "save", values, 11).Pop {
		t.Fatal("edit failed")
	}
	edited, err := d.HealthStrengthDraft(ctx, res.Draft)
	if err != nil || edited.Revision != 2 || edited.CardVersion != 2 {
		t.Fatal(edited, err)
	}
	if stale := strengthPageHTTP(t, s, editor, "save", values, 11); stale.Toast == "" || stale.Pop || strengthState(t, stale).Rev != 2 {
		t.Fatal("stale edit", stale)
	}
	_, err = s.Tool(ctx, assistantwire.HealthToolCall{Name: assistantwire.CapabilityHealthStrength, Machine: "computer", Session: "new-training", Args: json.RawMessage(`{"action":"show","id":"` + res.Draft + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	old, err := d.AssistantView(ctx, "training", res.Card)
	if err != nil {
		t.Fatal(err)
	}
	v, err := wire.ParseAssistantView(old.View)
	if err != nil || len(wire.Actions(v)) != 0 {
		t.Fatal("old card still actionable", err)
	}
	draft, err := d.HealthStrengthDraft(ctx, res.Draft)
	if err != nil || draft.Conversation != "new-training" || draft.CardVersion != 1 || draft.Revision != 3 {
		t.Fatal(draft, err)
	}
	a := assistantwire.HealthCardAction{Conversation: draft.Conversation, Key: draft.CardID, Version: 1, Action: "discard", ClientMsgID: "click", Declared: true}
	answer, err := s.CardAction(ctx, a)
	if err != nil || answer.Outcome != "done" {
		t.Fatal(answer, err)
	}
	retry, err := s.CardAction(ctx, a)
	if err != nil || retry.Outcome != "done" || !retry.At.Equal(answer.At) {
		t.Fatal(retry, err)
	}
	a.ClientMsgID = "second"
	other, err := s.CardAction(ctx, a)
	if err != nil || other.Outcome != "answered" {
		t.Fatal(other, err)
	}
	changes, err := d.HealthStrengthSetChanges(ctx, 0, 100)
	if err != nil || len(changes) != 0 {
		t.Fatal("discard leaked sync rows", changes, err)
	}
	editor.Rev = 3
	if settled := strengthPageHTTP(t, s, editor, "save", values, 11); settled.Toast == "" || settled.Pop || len(wire.Actions(settled.View)) != 0 {
		t.Fatal("settled edit", settled)
	}
}

func TestStrengthCardLanguagesAndReservedPageLink(t *testing.T) {
	h, ctx := strengthHost(t)
	h.pageBase = "https://example.com"
	s, d := serveHealth(t, h), h.d
	e := createStrengthExercise(t, s, ctx, "stack")
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		ctx := i18n.With(ctx, lang)
		out, err := strengthCall(s, ctx, `{"action":"draft","sets":[{"exercise":"`+e.ID+`","weight":40,"reps":10}]}`)
		if err != nil {
			t.Fatal(err)
		}
		var res struct{ Draft, Card string }
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatal(err)
		}
		row, err := d.AssistantView(ctx, "training", res.Card)
		if err != nil {
			t.Fatal(err)
		}
		v, err := wire.ParseAssistantView(row.View)
		if err != nil {
			t.Fatal(err)
		}
		if want := i18n.T(lang, "assistant-health_strength.pending"); v.Title != want {
			t.Fatalf("%s card title = %q, want %q", lang, v.Title, want)
		}
		found := false
		for _, a := range wire.Actions(v) {
			if a.ID == "adjust" {
				found = strings.Contains(a.Open, "/extension/-health-intake/pages?") && strings.Contains(a.Open, "strength.edit")
			}
		}
		if !found {
			t.Fatal("missing reserved edit link", string(row.View))
		}
	}
}
