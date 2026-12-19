package featurechanneladapt

import (
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

// ToolChannels is the channels Persona's settings tool may set, by wire name (docs/architecture/feature-channels.md,
// "Where people choose"): dev is chosen in Labs, on a device where Developing Persona is on.
func ToolChannels() []string { return []string{"stable", "beta"} }

// MovesBack says whether moving from channel from to channel to (wire names; empty or unknown is stable) goes to an
// older channel, which turns features off and none on.
func MovesBack(from, to string) bool {
	order := []featurechannel.Channel{featurechannel.ChannelStable(), featurechannel.ChannelBeta(), featurechannel.ChannelDev()}
	rank := func(name string) int { return slices.Index(order, Record{FeatureChannel: name}.Channel()) }
	return rank(to) < rank(from)
}

// ChannelView is what GET /api/v1/assistant says about r's channel (Channels), for settings that embed r and the
// owner's Labs choices labs; health says whether the manager runs the Health module.
func (r Record) ChannelView(labs assistantwire.UILabs, health bool) assistantwire.FeatureChannels {
	return Channels(labs, r, health)
}

// MoveToChannel puts r on channel next the way a PUT naming only feature_channel does (Edit), labs being the owner's
// Labs choices. A channel this version does not know is a defect: callers take next from ToolChannels.
func (r *Record) MoveToChannel(labs assistantwire.UILabs, next string) {
	_, moved, err := Edit(labs, *r, assistantwire.FeatureEdit{FeatureChannel: &next})
	if err != nil {
		defect.Raise("featurechanneladapt.Record.MoveToChannel", "an edit with no expected value failed: "+err.Error())
	}
	*r = moved
}
