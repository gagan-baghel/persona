package featurechanneladapt

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

// ChannelView is what GET /api/v1/assistant says about r's channel (Channels), for settings that embed r and the
// owner's Labs choices labs; health says whether the manager runs the Health module.
func (r Record) ChannelView(labs assistantwire.UILabs, health bool) assistantwire.FeatureChannels {
	return Channels(labs, r, health)
}

// MoveToChannel puts r on channel next the way a PUT naming only feature_channel does (Edit), labs being the owner's
// Labs choices. A channel this version does not know is a defect.
func (r *Record) MoveToChannel(labs assistantwire.UILabs, next string) {
	_, moved, err := Edit(labs, *r, assistantwire.FeatureEdit{FeatureChannel: &next})
	if err != nil {
		defect.Raise("featurechanneladapt.Record.MoveToChannel", "an edit with no expected value failed: "+err.Error())
	}
	*r = moved
}
