package featurechanneladapt

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// ownWrite is the feature whose choice keeps its own write: the context menu's ui_labs write plans the menu change
// (assistant/settings PlanMenu), so feature_overrides does not set it.
func ownWrite() featurechannel.Feature { return featurechannel.FeatureMainContextMenu() }

// Check is why a manager running modules refuses e before writing anything, or none: a channel this version does not
// know (unknown_feature_channel), an id spec/features.yaml does not register (unknown_feature), a removed feature
// (feature_removed), a feature whose choice is not a manager setting (feature_not_per_manager), the context menu,
// which keeps its ui_labs write (feature_set_through_ui_labs), or a feature needing a module the manager does not run
// (feature_module_off). An edit naming several is refused for the first id in sorted order.
func Check(e assistantwire.FeatureEdit, modules ...featurechannel.Module) opt.Option[assistantwire.FeatureEditRejection] {
	if e.FeatureChannel != nil && ChannelFromWire(*e.FeatureChannel).IsNone() {
		return opt.Some(assistantwire.FeatureEditRejection{Code: "unknown_feature_channel"})
	}
	removed := removedFeatures{}
	FromSettings(featurechannel.ChannelStable(), assistantwire.UILabs{}, Record{}).Accept(&removed)
	ids := make([]string, 0, len(e.FeatureOverrides))
	for id := range e.FeatureOverrides {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		f, failed := outcome.Unpack(FeatureFromWire(id))
		code := ""
		switch {
		case failed != nil:
			code = "unknown_feature"
		case slices.Contains(removed.features, f):
			return opt.Some(assistantwire.FeatureEditRejection{Code: "feature_removed", Feature: id, Removed: true})
		case f == ownWrite():
			code = "feature_set_through_ui_labs"
		case !slices.ContainsFunc(managerFields(), func(m managerField) bool { return m.feature == f }):
			code = "feature_not_per_manager"
		case !runs(f, modules):
			code = "feature_module_off"
		}
		if code != "" {
			return opt.Some(assistantwire.FeatureEditRejection{Code: code, Feature: id})
		}
	}
	return opt.None[assistantwire.FeatureEditRejection]()
}

// Edit is labs and r with e applied: the channel, and each choice written to the setting that stores it, nil
// returning the feature to following the channel. Moving to a channel is a choice of the stages it adds, so a feature
// at one of them no longer keeps its previous behavior. A feature e names, or one labs and r now hold a choice for, no
// longer keeps its previous behavior (Unchosen). It fails, changing nothing, when an expected value does not match
// what labs and r hold for a value e writes: the channel in effect, or the stored choice (nil being none). An edit
// Check refuses is a defect.
func Edit(labs assistantwire.UILabs, r Record, e assistantwire.FeatureEdit) (assistantwire.UILabs, Record, error) {
	if !Check(e, featurechannel.ModuleHealth()).IsNone() {
		defect.Raise("featurechanneladapt.Edit", "an edit Check refuses")
	}
	if e.FeatureChannel != nil && e.ExpectedFeatureChannel != nil && *e.ExpectedFeatureChannel != channelWire(r.Channel()) {
		return labs, r, errors.New("feature_channel setting changed")
	}
	stored := choicesByName(labs, r)
	names := map[string]string{}
	for _, m := range managerFields() {
		names[m.feature.Wire()] = m.name
	}
	for id, want := range e.ExpectedFeatureOverrides {
		if _, written := e.FeatureOverrides[id]; written && !sameChoice(stored[names[id]], want) {
			return labs, r, errors.New(id + " setting changed")
		}
	}
	if e.FeatureChannel != nil {
		from := r.Channel()
		r.FeatureChannel = *e.FeatureChannel
		r.FeatureKeptPrevious = keptAfterMove(r.FeatureKeptPrevious, from, r.Channel())
	}
	labsNames := labsByName(labs)
	for id, choice := range e.FeatureOverrides {
		doc, err := json.Marshal(map[string]*bool{names[id]: choice})
		if err == nil {
			if _, inLabs := labsNames[names[id]]; inLabs {
				err = json.Unmarshal(doc, &labs)
			} else {
				err = json.Unmarshal(doc, &r)
			}
		}
		if err != nil {
			defect.Raise("featurechanneladapt.Edit", "a choice that does not round-trip: "+err.Error())
		}
	}
	r.FeatureKeptPrevious = slices.DeleteFunc(slices.Clone(r.FeatureKeptPrevious), func(id string) bool {
		_, named := e.FeatureOverrides[id]
		return named
	})
	return labs, Unchosen(labs, r), nil
}

// sameChoice says whether two choices are the same, nil being no choice.
func sameChoice(a, b *bool) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// removedFeatures collects the features the registry holds as removed.
type removedFeatures struct{ features []featurechannel.Feature }

func (r *removedFeatures) VisitFeature(f featurechannel.Feature, _ featurechannel.Stage, _ featurechannel.Toggle,
	from featurechannel.Source) {
	if from == featurechannel.SourceRemoved() {
		r.features = append(r.features, f)
	}
}

// keptAfterMove is kept without the features a move from channel from to channel to turns on by the channel: the
// move chose them. Ids this version does not register stay.
func keptAfterMove(kept []string, from, to featurechannel.Channel) []string {
	before := featurechannel.Decide(featurechannel.RegistryAll(), featurechannel.NewChoices(from))
	after := featurechannel.Decide(featurechannel.RegistryAll(), featurechannel.NewChoices(to))
	return slices.DeleteFunc(slices.Clone(kept), func(id string) bool {
		f, failed := outcome.Unpack(FeatureFromWire(id))
		return failed == nil && after.On(f) && !before.On(f)
	})
}
