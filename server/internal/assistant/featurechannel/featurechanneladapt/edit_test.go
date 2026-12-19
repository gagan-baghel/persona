package featurechanneladapt

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// rejection is why Check refuses e, or the zero rejection when it accepts it.
func rejection(e assistantwire.FeatureEdit) assistantwire.FeatureEditRejection {
	var out assistantwire.FeatureEditRejection
	Check(e).Match(func(r assistantwire.FeatureEditRejection) { out = r }, func() {})
	return out
}

func choice(on bool) *bool { return &on }

// Check refuses what the manager cannot write before anything is written, and says which feature.
func TestCheckRefusesWhatTheManagerCannotWrite(t *testing.T) {
	canary := "canary"
	for _, tc := range []struct {
		name string
		edit assistantwire.FeatureEdit
		want assistantwire.FeatureEditRejection
	}{
		{"a channel this version does not know", assistantwire.FeatureEdit{FeatureChannel: &canary},
			assistantwire.FeatureEditRejection{Code: "unknown_feature_channel"}},
		{"an id the registry does not hold", assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"no_such": choice(true)}},
			assistantwire.FeatureEditRejection{Code: "unknown_feature", Feature: "no_such"}},
		{"a removed feature", assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"tasks_kernel": choice(false)}},
			assistantwire.FeatureEditRejection{Code: "feature_removed", Feature: "tasks_kernel", Removed: true}},
		{"a device's feature", assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"graph_narrow": choice(true)}},
			assistantwire.FeatureEditRejection{Code: "feature_not_per_manager", Feature: "graph_narrow"}},
		{"a feature with a setting of its own", assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"sota_tool_surface": nil}},
			assistantwire.FeatureEditRejection{Code: "feature_not_per_manager", Feature: "sota_tool_surface"}},
		{"the context menu", assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"main_context_menu": choice(true)}},
			assistantwire.FeatureEditRejection{Code: "feature_set_through_ui_labs", Feature: "main_context_menu"}},
	} {
		if got := rejection(tc.edit); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	beta := "beta"
	ok := assistantwire.FeatureEdit{FeatureChannel: &beta,
		FeatureOverrides: map[string]*bool{"review_report": choice(true), "readable_work_rows": nil}}
	if !Check(ok).IsNone() {
		t.Fatalf("Check refuses %+v: %+v", ok, rejection(ok))
	}
}

// Edit writes the channel and each choice to the setting that stores it; null returns a feature to the channel.
func TestEditWritesEachChoiceWhereItIsStored(t *testing.T) {
	beta := "beta"
	labs, r, err := Edit(assistantwire.UILabs{}, Record{}, assistantwire.FeatureEdit{FeatureChannel: &beta,
		FeatureOverrides: map[string]*bool{"review_report": choice(true), "readable_work_rows": choice(false)}})
	if err != nil {
		t.Fatal(err)
	}
	if r.FeatureChannel != "beta" || labs.ReviewReport != assistantwire.LabOn || r.ReadableWorkRows == nil ||
		*r.ReadableWorkRows {
		t.Fatalf("after the edit: channel %q, review_report %v, readable_work_rows %v", r.FeatureChannel,
			labs.ReviewReport, r.ReadableWorkRows)
	}
	labs, r, err = Edit(labs, r, assistantwire.FeatureEdit{
		FeatureOverrides: map[string]*bool{"review_report": nil, "readable_work_rows": nil}})
	if err != nil {
		t.Fatal(err)
	}
	if labs.ReviewReport != assistantwire.LabUnset || r.ReadableWorkRows != nil || r.FeatureChannel != "beta" {
		t.Fatalf("after null: review_report %v, readable_work_rows %v, channel %q", labs.ReviewReport, r.ReadableWorkRows,
			r.FeatureChannel)
	}
}

// An expected value that does not match what the manager holds refuses the edit and changes nothing; one that
// matches, null being no choice, lets it through.
func TestEditComparesExpectedValues(t *testing.T) {
	stable, beta, dev := "stable", "beta", "dev"
	labs, r := settingsWith(t, "review_report", "true")
	r.FeatureChannel = "beta"
	for name, e := range map[string]assistantwire.FeatureEdit{
		"channel": {FeatureChannel: &dev, ExpectedFeatureChannel: &stable},
		"choice": {FeatureOverrides: map[string]*bool{"review_report": choice(false)},
			ExpectedFeatureOverrides: map[string]*bool{"review_report": nil}},
	} {
		gotLabs, gotRecord, err := Edit(labs, r, e)
		if err == nil || gotLabs != labs || gotRecord.FeatureChannel != "beta" {
			t.Errorf("a stale %s: err %v, review_report %v, channel %q", name, err, gotLabs.ReviewReport,
				gotRecord.FeatureChannel)
		}
	}
	_, got, err := Edit(labs, r, assistantwire.FeatureEdit{FeatureChannel: &dev, ExpectedFeatureChannel: &beta,
		FeatureOverrides:         map[string]*bool{"readable_work_rows": choice(true)},
		ExpectedFeatureOverrides: map[string]*bool{"readable_work_rows": nil}})
	if err != nil || got.FeatureChannel != "dev" {
		t.Fatalf("matching expectations: err %v, channel %q", err, got.FeatureChannel)
	}
}
