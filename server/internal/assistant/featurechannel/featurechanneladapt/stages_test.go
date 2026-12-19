package featurechanneladapt

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A manager that has recorded nothing only records: every feature it decides, at its stage, and nothing kept.
func TestTheFirstRecordKeepsNothing(t *testing.T) {
	r := SeeStages(assistantwire.UILabs{}, Record{})
	if got, want := len(r.FeatureSeenStage), len(managerFields())+len(deviceFeatures()); got != want {
		t.Fatalf("%d stages recorded, want %d", got, want)
	}
	if r.FeatureSeenStage["terminal_webgl"] != "stable" || r.FeatureSeenStage["review_report"] != "beta" {
		t.Fatalf("recorded %v", r.FeatureSeenStage)
	}
	if len(r.FeatureKeptPrevious) != 0 {
		t.Fatalf("kept %v on the first record", r.FeatureKeptPrevious)
	}
}

// A replacing feature last seen in beta and stable now keeps its previous behavior on the stable channel, so the
// manager decides it off and says why; on beta it does not.
func TestAFeatureThatReachedStableKeepsThePreviousBehavior(t *testing.T) {
	before := SeeStages(assistantwire.UILabs{}, Record{})
	before.FeatureSeenStage["terminal_webgl"] = "beta"
	after := SeeStages(assistantwire.UILabs{}, before)
	if !slices.Equal(after.FeatureKeptPrevious, []string{"terminal_webgl"}) || after.FeatureSeenStage["terminal_webgl"] != "stable" {
		t.Fatalf("kept %v, seen %q", after.FeatureKeptPrevious, after.FeatureSeenStage["terminal_webgl"])
	}
	if d := decision(t, Channels(assistantwire.UILabs{}, after, false), "terminal_webgl"); d.Effective || d.Source != "kept_previous" {
		t.Errorf("terminal_webgl %+v, want off, kept_previous", d)
	}
	if again := SeeStages(assistantwire.UILabs{}, after); !slices.Equal(again.FeatureKeptPrevious, after.FeatureKeptPrevious) {
		t.Errorf("a second start changed what is kept: %v", again.FeatureKeptPrevious)
	}
	before.FeatureChannel = "beta"
	if onBeta := SeeStages(assistantwire.UILabs{}, before); len(onBeta.FeatureKeptPrevious) != 0 {
		t.Errorf("kept %v on the beta channel", onBeta.FeatureKeptPrevious)
	}
}

// A choice either way ends a kept previous behavior; ids this version does not register stay as a newer one wrote
// them.
func TestAChoiceEndsAKeptPreviousBehavior(t *testing.T) {
	labs, r := settingsWith(t, "review_report", "true")
	r.FeatureKeptPrevious = []string{"review_report", "verify_drawer", "from_a_newer_version"}
	r.FeatureSeenStage = map[string]string{"from_a_newer_version": "beta"}
	if got := Unchosen(labs, r).FeatureKeptPrevious; !slices.Equal(got, []string{"verify_drawer", "from_a_newer_version"}) {
		t.Errorf("Unchosen kept %v", got)
	}
	if seen := SeeStages(labs, r); seen.FeatureSeenStage["from_a_newer_version"] != "beta" {
		t.Errorf("a newer version's record was dropped: %v", seen.FeatureSeenStage)
	}
	_, edited, err := Edit(labs, r, assistantwire.FeatureEdit{FeatureOverrides: map[string]*bool{"verify_drawer": nil}})
	if err != nil || !slices.Equal(edited.FeatureKeptPrevious, []string{"from_a_newer_version"}) {
		t.Errorf("after naming verify_drawer: kept %v, err %v", edited.FeatureKeptPrevious, err)
	}
}
