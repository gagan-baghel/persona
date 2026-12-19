package settings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel/featurechanneladapt"
	"github.com/nwverse/persona/server/internal/assistant/memrecall"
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

// manager.json's assistant.memory_dreaming is a default the channel does not override, false included; without it,
// the channel decides, and a saved choice wins over both (#35758).
func TestMemoryDreamingFollowsTheFileThenTheChannel(t *testing.T) {
	no := false
	for _, tc := range []struct {
		name    string
		channel string
		saved   *bool
		h       assistantwire.Placement
		want    bool
	}{
		{"stable, nothing", "stable", nil, assistantwire.Placement{}, false},
		{"stable, the file on", "stable", nil, assistantwire.Placement{MemoryDreaming: true}, true},
		{"beta, nothing", "beta", nil, assistantwire.Placement{}, true},
		{"beta, the file off", "beta", nil, assistantwire.Placement{MemoryDreamingSet: true}, false},
		{"beta, saved off", "beta", &no, assistantwire.Placement{MemoryDreaming: true}, false},
	} {
		r := featurechanneladapt.Record{FeatureChannel: tc.channel, MemoryDreaming: tc.saved}
		if got := MemoryDreamingOn(assistantwire.UILabs{}, r, tc.h); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The tool surface's channel default follows the channel and a kept previous behavior, not the saved mode or the file,
// which ResolveToolSurface applies.
func TestToolSurfaceChannelDefault(t *testing.T) {
	if ToolSurfaceChannelOn(assistantwire.UILabs{}, featurechanneladapt.Record{}) {
		t.Error("on with stable")
	}
	if !ToolSurfaceChannelOn(assistantwire.UILabs{}, featurechanneladapt.Record{FeatureChannel: "beta"}) {
		t.Error("off with beta")
	}
	kept := featurechanneladapt.Record{FeatureChannel: "beta", FeatureKeptPrevious: []string{"sota_tool_surface"}}
	if ToolSurfaceChannelOn(assistantwire.UILabs{}, kept) {
		t.Error("on with beta while kept on its previous behavior")
	}
	view := featurechanneladapt.Channels(assistantwire.UILabs{}, FeatureRecord(featurechanneladapt.Record{FeatureChannel: "beta"},
		assistantwire.Placement{}, assistantwire.ToolSurfaceLegacy, assistantwire.ToolSurfaceCompact), true)
	for _, d := range view.Features {
		if d.Feature == "sota_tool_surface" && (!d.Effective || d.Source != "lock") {
			t.Errorf("with the file compact over a saved legacy: %+v", d)
		}
	}
}

// memrecall_snr follows PERSONA_MEMRECALL_SNR exactly as memrecall reads it, unset being off, through the registry's
// lock; attention_decay follows what manager.json says (#35758).
func TestServerLocksFollowTheFileAndTheEnvironment(t *testing.T) {
	for value, want := range map[string]bool{"": false, "0": false, "off": false, "1": true, "on": true, "YES": true} {
		t.Setenv(memrecall.EnvRecallSNR, value)
		if got := RecallSNROn(); got != want || got != memrecall.RecallSNREnabled(os.Getenv) {
			t.Errorf("%q: %v, want %v", value, got, want)
		}
	}
	t.Setenv(memrecall.EnvRecallSNR, "")
	view := featurechanneladapt.Channels(assistantwire.UILabs{}, ServerLocks(featurechanneladapt.Record{FeatureChannel: "dev"}, true), true)
	for _, d := range view.Features {
		switch d.Feature {
		case "attention_decay":
			if !d.Effective || d.Source != "lock" {
				t.Errorf("attention_decay with the file on: %+v", d)
			}
		case "memrecall_snr":
			if d.Effective || d.Source != "lock" {
				t.Errorf("memrecall_snr unset on dev: %+v", d)
			}
		}
	}
}
