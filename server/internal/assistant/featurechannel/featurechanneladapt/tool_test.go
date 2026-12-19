package featurechanneladapt

import "testing"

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
