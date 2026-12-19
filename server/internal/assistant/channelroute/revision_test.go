package channelroute

import (
	"testing"

	"github.com/nwverse/persona/server/internal/channel"
)

func TestChannelRevisionCoversSavedRoutingFields(t *testing.T) {
	view := channel.View{ID: "examplechat", Enabled: true}
	target := channel.Target{Kind: channel.TargetConversation, MachineID: "machine", SessionID: "conversation"}
	mode := channel.ThreadModePerTopic
	features := map[string]bool{channel.FeatureAsks: true, channel.FeaturePushes: false}
	base := Revision(view, 1, &target, mode, 8, features)
	for name, revision := range map[string]string{
		"enabled":      Revision(channel.View{ID: view.ID}, 1, &target, mode, 8, features),
		"version":      Revision(view, 2, &target, mode, 8, features),
		"target":       Revision(view, 1, &channel.Target{Kind: channel.TargetNew}, mode, 8, features),
		"conversation": Revision(view, 1, &channel.Target{Kind: target.Kind, MachineID: target.MachineID, SessionID: "another"}, mode, 8, features),
		"thread mode":  Revision(view, 1, &target, channel.ThreadModePerGroupAndTopic, 8, features),
		"idle hours":   Revision(view, 1, &target, mode, 16, features),
		"features":     Revision(view, 1, &target, mode, 8, map[string]bool{channel.FeatureAsks: true, channel.FeaturePushes: true}),
	} {
		if revision == base {
			t.Errorf("the revision stayed %q after changing %s", base, name)
		}
	}
}
