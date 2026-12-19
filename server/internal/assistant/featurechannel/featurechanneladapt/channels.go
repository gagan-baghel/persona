package featurechanneladapt

import (
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Channels is what GET /api/v1/assistant says about the feature channel of a manager whose owner chose labs and r,
// health saying whether it runs the Health module. It lists the features the manager decides: those whose choice is a
// manager setting, those the channel began to decide alongside manager.json (channel_since, with what the caller added to
// r), those manager.json or the environment lock once the caller adds the lock, and those scoped to a device, up to
// the channel. Removed features, those still decided under their own settings key, and those needing a module the
// manager does not run are not listed. Display windows are projected for the current UTC calendar day; tests and other
// in-package callers that need a fixed day use channelsAt.
func Channels(labs assistantwire.UILabs, r Record, health bool) assistantwire.FeatureChannels {
	return channelsAt(time.Now().UTC(), labs, r, health)
}

// channelsAt is Channels projected for the injectable calendar day now. The date drives only the Labs-versus-advanced
// display placement; it never changes the channel decision, effective state or an explicit choice. It stays unexported
// so the adapter's exported contract keeps the wire types alone; white-box tests inject a fixed day.
func channelsAt(now time.Time, labs assistantwire.UILabs, r Record, health bool) assistantwire.FeatureChannels {
	var modules []featurechannel.Module
	if health {
		modules = append(modules, featurechannel.ModuleHealth())
	}
	decide := func(c featurechannel.Channel) []assistantwire.FeatureDecision {
		listed := decisions{modules: modules, today: now, outside: r.outside}
		FromSettings(c, labs, r, modules...).Accept(&listed)
		return listed.out
	}
	current := r.Channel()
	out := assistantwire.FeatureChannels{FeatureChannel: channelWire(current), Features: decide(current),
		FeatureChannelChanges: map[string]assistantwire.FeatureChannelChange{}}
	for _, c := range []featurechannel.Channel{featurechannel.ChannelStable(), featurechannel.ChannelBeta(),
		featurechannel.ChannelDev()} {
		if c != current {
			out.FeatureChannelChanges[channelWire(c)] = changes(out.Features, decide(c))
		}
	}
	return out
}

// changes is what moving from the decisions in now to those in then turns on and off; both list the same features in
// the same order.
func changes(now, then []assistantwire.FeatureDecision) assistantwire.FeatureChannelChange {
	out := assistantwire.FeatureChannelChange{On: []string{}, Off: []string{}}
	for i, d := range then {
		switch {
		case d.Effective && !now[i].Effective:
			out.On = append(out.On, d.Feature)
		case !d.Effective && now[i].Effective:
			out.Off = append(out.Off, d.Feature)
		}
	}
	return out
}

// moduleNeed is one module a feature needs.
type moduleNeed struct {
	feature featurechannel.Feature
	module  featurechannel.Module
}

// runs says whether a manager running modules runs every module feature f needs.
func runs(f featurechannel.Feature, modules []featurechannel.Module) bool {
	for _, n := range moduleNeeds() {
		if n.feature == f && !slices.Contains(modules, n.module) {
			return false
		}
	}
	return true
}

// listed says whether Channels lists feature f.
func listed(f featurechannel.Feature) bool {
	if slices.Contains(deviceFeatures(), f) || slices.Contains(channelJoined(), f) {
		return true
	}
	return slices.ContainsFunc(managerFields(), func(m managerField) bool { return m.feature == f })
}

// decisions collects the listed features' decisions, in the registry's order.
type decisions struct {
	modules []featurechannel.Module
	today   time.Time
	outside outside
	out     []assistantwire.FeatureDecision
}

func (d *decisions) VisitFeature(f featurechannel.Feature, stage featurechannel.Stage, on featurechannel.Toggle,
	from featurechannel.Source) {
	if !(listed(f) || slices.Contains(lockedFeatures(), f) && d.outside.decides(f)) || !runs(f, d.modules) {
		return
	}
	var s stageWire
	stage.Accept(&s)
	var w sourceWire
	from.Accept(&w)
	decision := assistantwire.FeatureDecision{Feature: f.Wire(), Stage: s.wire, Effective: on == featurechannel.ToggleOn(),
		Source: w.wire, Cost: costWire(f)}
	applyDisplay(&decision, f, d.today)
	d.out = append(d.out, decision)
}

// costWire is what turning f on costs, as the wire carries it: "model" when it makes model calls, else "none".
func costWire(f featurechannel.Feature) string {
	if slices.Contains(modelCallers(), f) {
		return "model"
	}
	return "none"
}

// channelWire is c as the wire carries it.
func channelWire(c featurechannel.Channel) string {
	var w channelName
	c.Accept(&w)
	return w.wire
}

// channelName is a channel's wire name.
type channelName struct{ wire string }

func (w *channelName) VisitStable() { w.wire = "stable" }
func (w *channelName) VisitBeta()   { w.wire = "beta" }
func (w *channelName) VisitDev()    { w.wire = "dev" }

// stageWire is a stage's wire name.
type stageWire struct{ wire string }

func (w *stageWire) VisitDev()                          { w.wire = "dev" }
func (w *stageWire) VisitBeta()                         { w.wire = "beta" }
func (w *stageWire) VisitStable()                       { w.wire = "stable" }
func (w *stageWire) VisitDeprecated()                   { w.wire = "deprecated" }
func (w *stageWire) VisitRemoved(featurechannel.Toggle) { w.wire = "removed" }

// sourceWire is a source's wire name.
type sourceWire struct{ wire string }

func (w *sourceWire) VisitLock()         { w.wire = "lock" }
func (w *sourceWire) VisitDependency()   { w.wire = "dependency" }
func (w *sourceWire) VisitOverride()     { w.wire = "override" }
func (w *sourceWire) VisitFiledefault()  { w.wire = "file_default" }
func (w *sourceWire) VisitChannel()      { w.wire = "channel" }
func (w *sourceWire) VisitRemoved()      { w.wire = "removed" }
func (w *sourceWire) VisitKeptPrevious() { w.wire = "kept_previous" }
