package featurechanneladapt

import (
	"maps"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// SeeStages is r after a manager starts: the stage of each feature the manager decides recorded as seen, and each
// replacing feature that reached stable since the last record kept on its previous behavior while the owner has not
// chosen for it (featurechannel.Registry.Keeps). A feature the channel began to decide after it existed
// (channel_since) is kept the same way when the manager sees it for the first time on a channel that turns it on, so
// the upgrade turns nothing on (#35758). A manager that has recorded nothing, a fresh install or the first start of a
// version that records, only records; so does any other feature seen for the first time. Ids this version does not
// register keep what a newer version wrote.
func SeeStages(labs assistantwire.UILabs, r Record) Record {
	seen := stagesSeen{now: map[string]string{}}
	FromSettings(featurechannel.ChannelStable(), labs, r).Accept(&seen)
	registry, recorded := featurechannel.RegistryAll(), len(r.FeatureSeenStage) > 0
	kept := Unchosen(labs, r).FeatureKeptPrevious
	byChannel := featurechannel.Decide(registry, featurechannel.NewChoices(r.Channel()))
	for _, f := range seen.order {
		recordedStage, seenBefore := r.FeatureSeenStage[f.Wire()]
		before, failed := outcome.Unpack(featurechannel.ParseStage(recordedStage))
		replaced := failed == nil && registry.Keeps(f, before, r.Channel())
		// A feature the channel began to decide (channel_since), seen for the first time on a channel that turns it on.
		joined := !seenBefore && slices.Contains(channelJoined(), f) && byChannel.On(f) && !r.outside.decides(f)
		if recorded && (replaced || joined) && !chosen(labs, r, f) && !slices.Contains(kept, f.Wire()) {
			kept = append(kept, f.Wire())
		}
	}
	next := maps.Clone(r.FeatureSeenStage)
	if next == nil {
		next = map[string]string{}
	}
	maps.Copy(next, seen.now)
	r.FeatureSeenStage, r.FeatureKeptPrevious = next, kept
	return r
}

// Unchosen is r keeping the previous behavior only of features the owner has not chosen for: a choice either way ends
// it. Ids this version does not register stay.
func Unchosen(labs assistantwire.UILabs, r Record) Record {
	var kept []string
	for _, id := range r.FeatureKeptPrevious {
		f, failed := outcome.Unpack(FeatureFromWire(id))
		if failed != nil || !chosen(labs, r, f) {
			kept = append(kept, id)
		}
	}
	r.FeatureKeptPrevious = kept
	return r
}

// chosen says whether the owner's choice for feature f is stored in labs or r; a device's feature never is.
func chosen(labs assistantwire.UILabs, r Record, f featurechannel.Feature) bool {
	stored := choicesByName(labs, r)
	for _, m := range managerFields() {
		if m.feature == f {
			return stored[m.name] != nil
		}
	}
	return false
}

// stagesSeen collects the stage of each feature Channels lists, by id and in the registry's order.
type stagesSeen struct {
	now   map[string]string
	order []featurechannel.Feature
}

func (s *stagesSeen) VisitFeature(f featurechannel.Feature, stage featurechannel.Stage, _ featurechannel.Toggle,
	_ featurechannel.Source) {
	if !listed(f) {
		return
	}
	var w stageWire
	stage.Accept(&w)
	s.now[f.Wire()] = w.wire
	s.order = append(s.order, f)
}
