package launch

import (
	"cmp"
	"slices"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// CatalogModel is one model entry projected inside a ChannelCatalog, carrying its efforts, bridge tier, and recommendation flag.
// The zero CatalogModel is unset; only ProjectCatalog makes one.
type CatalogModel struct {
	canonical     ModelID
	displayName   opt.Option[LabelText]
	efforts       EffortList
	defaultEffort opt.Option[Effort]
	tier          EdgeTier
	recommended   ModelRecommended
}

// CatalogModelVisitor is told the identity and capabilities of one CatalogModel.
type CatalogModelVisitor interface {
	VisitCatalogModelIdentity(canonical ModelID, displayName opt.Option[LabelText])
	VisitCatalogModelCapabilities(efforts EffortList, defaultEffort opt.Option[Effort], tier EdgeTier, recommended ModelRecommended)
}

// Accept tells v the fields of m; the zero CatalogModel is a defect.
func (m CatalogModel) Accept(v CatalogModelVisitor) {
	if m.canonical == (ModelID{}) {
		defect.Raise("launch.CatalogModel.Accept", "the zero CatalogModel")
	}
	v.VisitCatalogModelIdentity(m.canonical, m.displayName)
	v.VisitCatalogModelCapabilities(m.efforts, m.defaultEffort, m.tier, m.recommended)
}

// CatalogModelList is an ordered collection of CatalogModel entries (capped at 16 per channel).
// The zero CatalogModelList is empty.
type CatalogModelList struct{ catalogModelList []CatalogModel }

// IsEmpty reports whether l holds no models.
func (l CatalogModelList) IsEmpty() bool { return len(l.catalogModelList) == 0 }

// CatalogModelListVisitor is told each CatalogModel in order.
type CatalogModelListVisitor interface {
	VisitCatalogModelItem(model CatalogModel)
}

// Accept tells v each CatalogModel in order.
func (l CatalogModelList) Accept(v CatalogModelListVisitor) {
	for _, m := range l.catalogModelList {
		v.VisitCatalogModelItem(m)
	}
}

// ChannelCatalog is one runnable channel under a RuntimeCatalog on one online computer.
// Models are capped at 16 entries, with overflow recording how many more models exist on the channel.
// The zero ChannelCatalog is unset; only ProjectCatalog makes one.
type ChannelCatalog struct {
	channel     ChannelName
	displayName opt.Option[LabelText]
	kind        ChannelKind
	policy      ModelPolicy
	models      CatalogModelList
	overflow    Count
}

// ChannelCatalogVisitor is told the channel metadata and its capped model list plus overflow count.
type ChannelCatalogVisitor interface {
	VisitChannelCatalogMeta(channel ChannelName, displayName opt.Option[LabelText], kind ChannelKind, policy ModelPolicy)
	VisitChannelCatalogModels(models CatalogModelList, overflow Count)
}

// Accept tells v the channel metadata and models; the zero ChannelCatalog is a defect.
func (c ChannelCatalog) Accept(v ChannelCatalogVisitor) {
	if c.channel == (ChannelName{}) {
		defect.Raise("launch.ChannelCatalog.Accept", "the zero ChannelCatalog")
	}
	v.VisitChannelCatalogMeta(c.channel, c.displayName, c.kind, c.policy)
	v.VisitChannelCatalogModels(c.models, c.overflow)
}

// ChannelCatalogList is an ordered collection of ChannelCatalog entries. The zero ChannelCatalogList is empty.
type ChannelCatalogList struct{ channelCatalogList []ChannelCatalog }

// IsEmpty reports whether l holds no channels.
func (l ChannelCatalogList) IsEmpty() bool { return len(l.channelCatalogList) == 0 }

// ChannelCatalogListVisitor is told each ChannelCatalog in order.
type ChannelCatalogListVisitor interface {
	VisitChannelCatalogItem(ch ChannelCatalog)
}

// Accept tells v each ChannelCatalog in order.
func (l ChannelCatalogList) Accept(v ChannelCatalogListVisitor) {
	for _, c := range l.channelCatalogList {
		v.VisitChannelCatalogItem(c)
	}
}

// RuntimeCatalog is one installed runtime on an online computer and the channels it can run through.
// The zero RuntimeCatalog is unset; only ProjectCatalog makes one.
type RuntimeCatalog struct {
	runtime  RuntimeName
	channels ChannelCatalogList
}

// RuntimeCatalogVisitor is told one runtime and its runnable channels.
type RuntimeCatalogVisitor interface {
	VisitRuntimeCatalog(runtime RuntimeName, channels ChannelCatalogList)
}

// Accept tells v the runtime and channels; the zero RuntimeCatalog is a defect.
func (r RuntimeCatalog) Accept(v RuntimeCatalogVisitor) {
	if r.runtime == (RuntimeName{}) {
		defect.Raise("launch.RuntimeCatalog.Accept", "the zero RuntimeCatalog")
	}
	v.VisitRuntimeCatalog(r.runtime, r.channels)
}

// RuntimeCatalogList is an ordered collection of RuntimeCatalog entries. The zero RuntimeCatalogList is empty.
type RuntimeCatalogList struct{ runtimeCatalogList []RuntimeCatalog }

// IsEmpty reports whether l holds no runtimes.
func (l RuntimeCatalogList) IsEmpty() bool { return len(l.runtimeCatalogList) == 0 }

// RuntimeCatalogListVisitor is told each RuntimeCatalog in order.
type RuntimeCatalogListVisitor interface {
	VisitRuntimeCatalogItem(rt RuntimeCatalog)
}

// Accept tells v each RuntimeCatalog in order.
func (l RuntimeCatalogList) Accept(v RuntimeCatalogListVisitor) {
	for _, r := range l.runtimeCatalogList {
		v.VisitRuntimeCatalogItem(r)
	}
}

// MachineCatalog is one online computer's runnable runtime x channel x model view.
// The zero MachineCatalog is unset; only ProjectCatalog makes one.
type MachineCatalog struct {
	machine     agentref.MachineID
	displayName opt.Option[LabelText]
	runtimes    RuntimeCatalogList
}

// MachineCatalogVisitor is told one computer's identity and runnable runtimes.
type MachineCatalogVisitor interface {
	VisitMachineCatalog(machine agentref.MachineID, displayName opt.Option[LabelText], runtimes RuntimeCatalogList)
}

// Accept tells v the computer and its runtimes; the zero MachineCatalog is a defect.
func (m MachineCatalog) Accept(v MachineCatalogVisitor) {
	var noMachine agentref.MachineID
	if m.machine == noMachine {
		defect.Raise("launch.MachineCatalog.Accept", "the zero MachineCatalog")
	}
	v.VisitMachineCatalog(m.machine, m.displayName, m.runtimes)
}

// MachineCatalogList is an ordered collection of MachineCatalog entries. The zero MachineCatalogList is empty.
type MachineCatalogList struct{ machineCatalogList []MachineCatalog }

// IsEmpty reports whether l holds no computers.
func (l MachineCatalogList) IsEmpty() bool { return len(l.machineCatalogList) == 0 }

// MachineCatalogListVisitor is told each MachineCatalog in order.
type MachineCatalogListVisitor interface {
	VisitMachineCatalogItem(mc MachineCatalog)
}

// Accept tells v each MachineCatalog in order.
func (l MachineCatalogList) Accept(v MachineCatalogListVisitor) {
	for _, m := range l.machineCatalogList {
		v.VisitMachineCatalogItem(m)
	}
}

// CatalogView is the single canonical capability projection shared by all four discovery outlets
// (/api/v1/execution/catalog, a2a_sessions presets=true, machines_list detail=launch, and launch error refusals).
// The zero CatalogView is empty.
type CatalogView struct{ catalogView MachineCatalogList }

// IsEmpty reports whether v contains no online computers.
func (v CatalogView) IsEmpty() bool { return len(v.catalogView.machineCatalogList) == 0 }

// CatalogViewVisitor is told the projected online computers in deterministic order.
type CatalogViewVisitor interface {
	VisitCatalogView(machines MachineCatalogList)
}

// Accept tells vis the computers in v.
func (v CatalogView) Accept(vis CatalogViewVisitor) {
	vis.VisitCatalogView(v.catalogView)
}

// ProjectCatalog computes the canonical CatalogView from facts, optionally filtered to one computer.
// Only online computers and runnable (runtime, channel) pairs are included; each channel lists at most 16 models
// with the remaining count reported in overflow.
func ProjectCatalog(facts LaunchFacts, machineFilter opt.Option[agentref.MachineID]) CatalogView {
	sortedMachines := slices.Clone(facts.machines.machineFactList)
	sortedRuntimes := slices.Clone(facts.runtimes.runtimeDeclList)
	slices.SortStableFunc(sortedRuntimes, func(a, b RuntimeDecl) int {
		return cmp.Compare(a.name.runtimeName, b.name.runtimeName)
	})
	sortedChannels := slices.Clone(facts.channels.channelDeclList)
	slices.SortStableFunc(sortedChannels, func(a, b ChannelDecl) int {
		return cmp.Compare(a.name.channelName, b.name.channelName)
	})

	var projected []MachineCatalog
	for _, m := range sortedMachines {
		if m.online != MachineStatusOnline() {
			continue
		}
		if !machineFilter.IsNone() && unwrapMachineID(machineFilter) != m.id {
			continue
		}
		var runtimes []RuntimeCatalog
		for _, rt := range sortedRuntimes {
			if m.readiness == ReadinessKnown() && !m.hasRuntime(rt.name) {
				continue
			}
			var channels []ChannelCatalog
			for _, ch := range sortedChannels {
				// Project only healthy pairs: the same unhealthyPairs fact (HealthRecords, the source of
				// machines_list failing_launchers) that selection skips in selectBestPair must not be listed as
				// runnable in the catalog. A pair with no health evidence stays listed.
				if !pairCompatible(rt, ch) || !channelReadyOnMachine(m, ch) || m.isPairUnhealthy(rt.name, ch.name) {
					continue
				}
				mc := buildPairCandidatesNoAlts(m, rt, ch)
				models, overflow := projectChannelModels(mc.offers.modelOfferList, rt.efforts)
				channels = append(channels, ChannelCatalog{
					channel:     ch.name,
					displayName: ch.displayName,
					kind:        ch.kind,
					policy:      ch.policy,
					models:      CatalogModelList{catalogModelList: models},
					overflow:    overflow,
				})
			}
			if len(channels) > 0 {
				runtimes = append(runtimes, RuntimeCatalog{
					runtime:  rt.name,
					channels: ChannelCatalogList{channelCatalogList: channels},
				})
			}
		}
		projected = append(projected, MachineCatalog{
			machine:     m.id,
			displayName: m.displayName,
			runtimes:    RuntimeCatalogList{runtimeCatalogList: runtimes},
		})
	}
	return CatalogView{catalogView: MachineCatalogList{machineCatalogList: projected}}
}

func projectChannelModels(offers []ModelOffer, runtimeEfforts EffortList) ([]CatalogModel, Count) {
	if len(offers) == 0 {
		return nil, Count{count: 0}
	}
	limit := len(offers)
	overflow := 0
	if limit > maxCatalogModels {
		overflow = limit - maxCatalogModels
		limit = maxCatalogModels
	}
	out := make([]CatalogModel, 0, limit)
	for i := 0; i < limit; i++ {
		o := offers[i]
		efforts := o.efforts
		if len(efforts.effortList) == 0 {
			efforts = runtimeEfforts
		}
		rec := o.recommended
		if o.tier == EdgeTierBridgedExperimental() {
			rec = ModelRecommendedNo()
		}
		out = append(out, CatalogModel{
			canonical:     o.canonical,
			displayName:   o.displayName,
			efforts:       efforts,
			defaultEffort: o.defaultEffort,
			tier:          o.tier,
			recommended:   rec,
		})
	}
	return out, Count{count: overflow}
}
