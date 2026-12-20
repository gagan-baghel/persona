package settings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel/featurechanneladapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A feature edit the manager cannot write is refused before anything is written: 409 for a removed feature, 400 for
// the rest, with the reason's code; one it can write passes.
func TestAcceptFeatureEditRefusesWithTheReason(t *testing.T) {
	on, canary := true, "canary"
	for _, tc := range []struct {
		name   string
		fields ProfileFields
		edit   assistantwire.FeatureEdit
		status int
		code   string
	}{
		{"a removed feature", nil, assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"tasks_kernel": &on}},
			http.StatusConflict, "feature_removed"},
		{"an unknown channel", nil, assistantwire.FeatureEdit{FeatureChannel: &canary}, http.StatusBadRequest,
			"unknown_feature_channel"},
		{"a choice the patch also sets by name", ProfileFields{"review_report": json.RawMessage("false")},
			assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"review_report": &on}}, http.StatusBadRequest,
			"feature_set_twice"},
		{"a feature of a module the manager does not run", nil,
			assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"health_strength_atlas": &on}}, http.StatusBadRequest,
			"feature_module_off"},
	} {
		w := httptest.NewRecorder()
		if AcceptFeatureEdit(w, tc.fields, tc.edit, false) {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != tc.status || body.Code != tc.code {
			t.Errorf("%s: %d %s (%v), want %d %s", tc.name, w.Code, w.Body.String(), err, tc.status, tc.code)
		}
	}
	w := httptest.NewRecorder()
	if !AcceptFeatureEdit(w, ProfileFields{"feature_overrides": nil},
		assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"review_report": &on, "health_strength_atlas": &on}}, true) {
		t.Fatalf("refused a writable choice: %d %s", w.Code, w.Body.String())
	}
}

// PatchLabs writes the feature edit after the Labs patch; a stale expected channel is ErrLabsConflict and changes
// nothing.
func TestPatchLabsWritesTheFeatureEdit(t *testing.T) {
	beta, stable := "beta", "stable"
	var labs assistantwire.UILabs
	var r featurechanneladapt.Record
	if err := PatchLabs(&labs, &r, assistantwire.UILabs{}, nil, nil, assistantwire.FeatureEdit{FeatureChannel: &beta,
		ExpectedFeatureChannel: &stable}); err != nil || r.FeatureChannel != "beta" {
		t.Fatalf("first write: err %v, channel %q", err, r.FeatureChannel)
	}
	err := PatchLabs(&labs, &r, assistantwire.UILabs{}, nil, nil, assistantwire.FeatureEdit{FeatureChannel: &stable,
		ExpectedFeatureChannel: &stable})
	if !errors.Is(err, ErrLabsConflict) || r.FeatureChannel != "beta" {
		t.Fatalf("stale write: err %v, channel %q", err, r.FeatureChannel)
	}
}

// stageStore is a settings store holding one JSON document under one key, counting writes.
type stageStore struct {
	doc    []byte
	writes int
}

func (s *stageStore) Setting(_ context.Context, _ string, out any) (bool, error) {
	if s.doc == nil {
		return false, nil
	}
	return true, json.Unmarshal(s.doc, out)
}

func (s *stageStore) PutSetting(_ context.Context, _ string, v any) error {
	doc, err := json.Marshal(v)
	s.doc, s.writes = doc, s.writes+1
	return err
}

// SeeFeatureStages writes only the two members it owns, only when they change, and never creates settings.
func TestSeeFeatureStagesWritesOnlyItsRecord(t *testing.T) {
	ctx := context.Background()
	changed := 0
	empty := &stageStore{}
	SeeFeatureStages(ctx, empty, ProfileKey, func() { changed++ }, t.Logf)
	if empty.doc != nil || changed != 0 {
		t.Fatalf("created settings: %s", empty.doc)
	}
	st := &stageStore{doc: []byte(`{"review_report":true,"some_newer_member":{"kept":1}}`)}
	SeeFeatureStages(ctx, st, ProfileKey, func() { changed++ }, t.Logf)
	var after map[string]json.RawMessage
	if err := json.Unmarshal(st.doc, &after); err != nil || st.writes != 1 || changed != 1 {
		t.Fatalf("first start: %d writes, %d changes, err %v", st.writes, changed, err)
	}
	if string(after["review_report"]) != "true" || string(after["some_newer_member"]) != `{"kept":1}` ||
		!strings.Contains(string(after["feature_seen_stage"]), `"review_report":"beta"`) {
		t.Fatalf("after the first start: %s", st.doc)
	}
	SeeFeatureStages(ctx, st, ProfileKey, func() { changed++ }, t.Logf)
	if st.writes != 1 || changed != 1 {
		t.Fatalf("an unchanged record was written again: %d writes", st.writes)
	}
}
