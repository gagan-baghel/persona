package settings

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel/featurechanneladapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Every feature a channel can list has a title on the card, and every channel a name.
func TestEveryChannelFeatureHasACardTitle(t *testing.T) {
	view := featurechanneladapt.Channels(assistantwire.UILabs{}, featurechanneladapt.Record{FeatureChannel: "dev"}, true)
	if len(view.Features) == 0 {
		t.Fatal("no features listed")
	}
	for _, d := range view.Features {
		if !i18n.Has("assistant-settings_tool.labs." + d.Feature) {
			t.Errorf("no card title for %s", d.Feature)
		}
	}
	for _, c := range append(toolChannels(), view.FeatureChannel) {
		if !i18n.Has("assistant-settings_tool.features_channel_" + c) {
			t.Errorf("no name for channel %s", c)
		}
	}
}

// The tool offers stable and beta, and only a move to an older channel goes back.
func TestTheToolMovesBetweenStableAndBeta(t *testing.T) {
	if got := toolChannels(); len(got) != 2 || got[0] != "stable" || got[1] != "beta" {
		t.Fatalf("toolChannels() = %v", got)
	}
	for _, tc := range []struct {
		from, to string
		back     bool
	}{{"beta", "stable", true}, {"dev", "beta", true}, {"", "beta", false}, {"stable", "beta", false}, {"beta", "beta", false},
		{"future", "beta", false}, {"beta", "future", true}} {
		if got := movesBack(tc.from, tc.to); got != tc.back {
			t.Errorf("movesBack(%q, %q) = %v, want %v", tc.from, tc.to, got, tc.back)
		}
	}
}

// The card's line names what a move turns on and off, marking a feature that makes model calls.
func TestChannelNoteNamesWhatChanges(t *testing.T) {
	now := assistantwire.FeatureChannels{FeatureChannel: "stable",
		Features: []assistantwire.FeatureDecision{{Feature: "verify_drawer", Cost: "none"}, {Feature: "timeline_highlights", Cost: "model"}},
		FeatureChannelChanges: map[string]assistantwire.FeatureChannelChange{
			"beta": {On: []string{"verify_drawer", "timeline_highlights"}, Off: []string{}}}}
	got := channelNote(now, "beta")(i18n.ZhHans)
	want := "会打开：" + i18n.T(i18n.ZhHans, "assistant-settings_tool.labs.verify_drawer") + "、" +
		i18n.T(i18n.ZhHans, "assistant-settings_tool.labs.timeline_highlights") + "（会用模型额度）"
	if got != want {
		t.Errorf("note = %q, want %q", got, want)
	}
	if got := channelNote(now, "dev")(i18n.En); got != "" {
		t.Errorf("a move that changes nothing notes %q", got)
	}
	if got := channelLabel(i18n.En, "beta"); got != "Early access" {
		t.Errorf("label = %q", got)
	}
}
