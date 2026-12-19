package featurechanneladapt

import (
	"slices"
	"testing"
)

// The settings tool offers stable and beta, and only a move to an older channel goes back.
func TestTheToolMovesBetweenStableAndBeta(t *testing.T) {
	if got := ToolChannels(); !slices.Equal(got, []string{"stable", "beta"}) {
		t.Fatalf("ToolChannels() = %v", got)
	}
	for _, tc := range []struct {
		from, to string
		back     bool
	}{{"beta", "stable", true}, {"dev", "beta", true}, {"", "beta", false}, {"stable", "beta", false}, {"beta", "beta", false},
		{"future", "beta", false}, {"beta", "future", true}} {
		if got := MovesBack(tc.from, tc.to); got != tc.back {
			t.Errorf("MovesBack(%q, %q) = %v, want %v", tc.from, tc.to, got, tc.back)
		}
	}
}

// Moving a record's channel is the PUT's edit: the channel changes, a choice stays, and the view follows.
func TestMoveToChannelEditsAsAPutDoes(t *testing.T) {
	labs, r := settingsWith(t, "review_report", "false")
	r.MoveToChannel(labs, "beta")
	if r.FeatureChannel != "beta" {
		t.Fatalf("channel %q, want beta", r.FeatureChannel)
	}
	view := r.ChannelView(labs, true)
	if d := decision(t, view, "verify_drawer"); !d.Effective || d.Source != "channel" {
		t.Errorf("verify_drawer %+v, want on by the channel", d)
	}
	if d := decision(t, view, "review_report"); d.Effective || d.Source != "override" {
		t.Errorf("review_report %+v, want off by the owner's choice", d)
	}
	if view.FeatureChannel != Channels(labs, r, true).FeatureChannel || len(view.FeatureChannelChanges) != 2 {
		t.Errorf("ChannelView differs from Channels: %+v", view)
	}
}
