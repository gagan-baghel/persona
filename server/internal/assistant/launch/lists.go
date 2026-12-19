package launch

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

// EffortList is an ordered collection of thinking effort levels. The zero EffortList is empty.
type EffortList struct{ effortList []Effort }

// NewEffortList builds an EffortList from items; a zero Effort in items is a defect.
func NewEffortList(items []Effort) EffortList {
	for _, item := range items {
		if item == (Effort{}) {
			defect.Raise("launch.NewEffortList", "a zero Effort")
		}
	}
	return EffortList{effortList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no efforts.
func (l EffortList) IsEmpty() bool { return len(l.effortList) == 0 }

// EffortListVisitor is told each effort in an EffortList in order.
type EffortListVisitor interface {
	VisitEffortItem(effort Effort)
}

// Accept tells v each effort in order.
func (l EffortList) Accept(v EffortListVisitor) {
	for _, item := range l.effortList {
		v.VisitEffortItem(item)
	}
}

// EffortModelMapping pairs a thinking effort level with the concrete wire model ID a runtime expects for it.
// The zero EffortModelMapping is unset; only NewEffortModelMapping makes one.
type EffortModelMapping struct {
	effort Effort
	model  ModelID
}

// NewEffortModelMapping builds an EffortModelMapping; a zero Effort or zero ModelID is a defect.
func NewEffortModelMapping(effort Effort, model ModelID) EffortModelMapping {
	if effort == (Effort{}) {
		defect.Raise("launch.NewEffortModelMapping", "the zero Effort")
	}
	if model == (ModelID{}) {
		defect.Raise("launch.NewEffortModelMapping", "the zero ModelID")
	}
	return EffortModelMapping{effort: effort, model: model}
}

// EffortModelList is an ordered collection of per-effort concrete wire model IDs. The zero EffortModelList is empty.
type EffortModelList struct{ effortModelList []EffortModelMapping }

// NewEffortModelList builds an EffortModelList; a zero EffortModelMapping in items is a defect.
func NewEffortModelList(items []EffortModelMapping) EffortModelList {
	for _, item := range items {
		if item.effort == (Effort{}) || item.model == (ModelID{}) {
			defect.Raise("launch.NewEffortModelList", "a zero EffortModelMapping")
		}
	}
	return EffortModelList{effortModelList: slices.Clone(items)}
}

func (l EffortModelList) lookup(effort Effort) (ModelID, bool) {
	for _, item := range l.effortModelList {
		if item.effort == effort {
			return item.model, true
		}
	}
	return ModelID{}, false
}

// ProtocolList is an ordered collection of wire protocols. The zero ProtocolList is empty.
type ProtocolList struct{ protocolList []Protocol }

// NewProtocolList builds a ProtocolList; a zero Protocol in items is a defect.
func NewProtocolList(items []Protocol) ProtocolList {
	for _, item := range items {
		if item == (Protocol{}) {
			defect.Raise("launch.NewProtocolList", "a zero Protocol")
		}
	}
	return ProtocolList{protocolList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no protocols.
func (l ProtocolList) IsEmpty() bool { return len(l.protocolList) == 0 }

// ModelFamilyList is an ordered collection of model families. The zero ModelFamilyList is empty.
type ModelFamilyList struct{ modelFamilyList []ModelFamily }

// NewModelFamilyList builds a ModelFamilyList; a zero ModelFamily in items is a defect.
func NewModelFamilyList(items []ModelFamily) ModelFamilyList {
	for _, item := range items {
		if item == (ModelFamily{}) {
			defect.Raise("launch.NewModelFamilyList", "a zero ModelFamily")
		}
	}
	return ModelFamilyList{modelFamilyList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no families.
func (l ModelFamilyList) IsEmpty() bool { return len(l.modelFamilyList) == 0 }

// RuntimeNameList is an ordered collection of runtime names. The zero RuntimeNameList is empty.
type RuntimeNameList struct{ runtimeNameList []RuntimeName }

// NewRuntimeNameList builds a RuntimeNameList; a zero RuntimeName in items is a defect.
func NewRuntimeNameList(items []RuntimeName) RuntimeNameList {
	for _, item := range items {
		if item == (RuntimeName{}) {
			defect.Raise("launch.NewRuntimeNameList", "a zero RuntimeName")
		}
	}
	return RuntimeNameList{runtimeNameList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no runtimes.
func (l RuntimeNameList) IsEmpty() bool { return len(l.runtimeNameList) == 0 }

// ChannelNameList is an ordered collection of channel names. The zero ChannelNameList is empty.
type ChannelNameList struct{ channelNameList []ChannelName }

// NewChannelNameList builds a ChannelNameList; a zero ChannelName in items is a defect.
func NewChannelNameList(items []ChannelName) ChannelNameList {
	for _, item := range items {
		if item == (ChannelName{}) {
			defect.Raise("launch.NewChannelNameList", "a zero ChannelName")
		}
	}
	return ChannelNameList{channelNameList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no channels.
func (l ChannelNameList) IsEmpty() bool { return len(l.channelNameList) == 0 }

// PoolNameList is an ordered collection of execution pool names. The zero PoolNameList is empty.
type PoolNameList struct{ poolNameList []PoolName }

// NewPoolNameList builds a PoolNameList; a zero PoolName in items is a defect.
func NewPoolNameList(items []PoolName) PoolNameList {
	for _, item := range items {
		if item == (PoolName{}) {
			defect.Raise("launch.NewPoolNameList", "a zero PoolName")
		}
	}
	return PoolNameList{poolNameList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no pools.
func (l PoolNameList) IsEmpty() bool { return len(l.poolNameList) == 0 }

// ModelQueryList is an ordered collection of model queries or aliases. The zero ModelQueryList is empty.
type ModelQueryList struct{ modelQueryList []ModelQuery }

// NewModelQueryList builds a ModelQueryList; a zero ModelQuery in items is a defect.
func NewModelQueryList(items []ModelQuery) ModelQueryList {
	for _, item := range items {
		if item == (ModelQuery{}) {
			defect.Raise("launch.NewModelQueryList", "a zero ModelQuery")
		}
	}
	return ModelQueryList{modelQueryList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no queries.
func (l ModelQueryList) IsEmpty() bool { return len(l.modelQueryList) == 0 }

// ModelIDList is an ordered collection of canonical model IDs (for example ambiguous candidates).
// The zero ModelIDList is empty.
type ModelIDList struct{ modelIDList []ModelID }

// NewModelIDList builds a ModelIDList; a zero ModelID in items is a defect.
func NewModelIDList(items []ModelID) ModelIDList {
	for _, item := range items {
		if item == (ModelID{}) {
			defect.Raise("launch.NewModelIDList", "a zero ModelID")
		}
	}
	return ModelIDList{modelIDList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no model IDs.
func (l ModelIDList) IsEmpty() bool { return len(l.modelIDList) == 0 }

// ModelIDListVisitor is told each ModelID in a ModelIDList in order.
type ModelIDListVisitor interface {
	VisitModelIDItem(id ModelID)
}

// Accept tells v each model ID in order.
func (l ModelIDList) Accept(v ModelIDListVisitor) {
	for _, item := range l.modelIDList {
		v.VisitModelIDItem(item)
	}
}

// ExecAlternativeList is an ordered collection of runnable (runtime, channel) alternatives (capped at 3).
// The zero ExecAlternativeList is empty.
type ExecAlternativeList struct{ execAlternativeList []ExecAlternative }

// NewExecAlternativeList builds an ExecAlternativeList; a zero ExecAlternative in items is a defect.
func NewExecAlternativeList(items []ExecAlternative) ExecAlternativeList {
	for _, item := range items {
		if item.runtime == (RuntimeName{}) {
			defect.Raise("launch.NewExecAlternativeList", "a zero ExecAlternative")
		}
	}
	return ExecAlternativeList{execAlternativeList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no alternatives.
func (l ExecAlternativeList) IsEmpty() bool { return len(l.execAlternativeList) == 0 }

// ExecAlternativeListVisitor is told each ExecAlternative in order.
type ExecAlternativeListVisitor interface {
	VisitAlternativeItem(alt ExecAlternative)
}

// Accept tells v each alternative in order.
func (l ExecAlternativeList) Accept(v ExecAlternativeListVisitor) {
	for _, item := range l.execAlternativeList {
		v.VisitAlternativeItem(item)
	}
}

// ModelOfferList is an ordered collection of ModelOffers. The zero ModelOfferList is empty.
type ModelOfferList struct{ modelOfferList []ModelOffer }

// NewModelOfferList builds a ModelOfferList; a zero ModelOffer in items is a defect.
func NewModelOfferList(items []ModelOffer) ModelOfferList {
	for _, item := range items {
		if item.canonical == (ModelID{}) {
			defect.Raise("launch.NewModelOfferList", "a zero ModelOffer")
		}
	}
	return ModelOfferList{modelOfferList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no offers.
func (l ModelOfferList) IsEmpty() bool { return len(l.modelOfferList) == 0 }

// ModelOfferListVisitor is told each ModelOffer in order.
type ModelOfferListVisitor interface {
	VisitModelOfferItem(offer ModelOffer)
}

// Accept tells v each offer in order.
func (l ModelOfferList) Accept(v ModelOfferListVisitor) {
	for _, item := range l.modelOfferList {
		v.VisitModelOfferItem(item)
	}
}

// RuntimeDeclList is an ordered collection of runtime declarations. The zero RuntimeDeclList is empty.
type RuntimeDeclList struct{ runtimeDeclList []RuntimeDecl }

// NewRuntimeDeclList builds a RuntimeDeclList; a zero RuntimeDecl in items is a defect.
func NewRuntimeDeclList(items []RuntimeDecl) RuntimeDeclList {
	for _, item := range items {
		if item.name == (RuntimeName{}) {
			defect.Raise("launch.NewRuntimeDeclList", "a zero RuntimeDecl")
		}
	}
	return RuntimeDeclList{runtimeDeclList: slices.Clone(items)}
}

// ChannelDeclList is an ordered collection of channel declarations. The zero ChannelDeclList is empty.
type ChannelDeclList struct{ channelDeclList []ChannelDecl }

// NewChannelDeclList builds a ChannelDeclList; a zero ChannelDecl in items is a defect.
func NewChannelDeclList(items []ChannelDecl) ChannelDeclList {
	for _, item := range items {
		if item.name == (ChannelName{}) {
			defect.Raise("launch.NewChannelDeclList", "a zero ChannelDecl")
		}
	}
	return ChannelDeclList{channelDeclList: slices.Clone(items)}
}

// LauncherBindingList is an ordered collection of legacy launcher bindings. The zero LauncherBindingList is empty.
type LauncherBindingList struct{ launcherBindingList []LauncherBinding }

// NewLauncherBindingList builds a LauncherBindingList; a zero LauncherBinding in items is a defect.
func NewLauncherBindingList(items []LauncherBinding) LauncherBindingList {
	for _, item := range items {
		if item.alias == (LauncherAlias{}) {
			defect.Raise("launch.NewLauncherBindingList", "a zero LauncherBinding")
		}
	}
	return LauncherBindingList{launcherBindingList: slices.Clone(items)}
}

// MachinePairOfferList is an ordered collection of per-(runtime, channel) live catalogs on a computer.
// The zero MachinePairOfferList is empty.
type MachinePairOfferList struct{ machinePairOfferList []MachinePairOffer }

// NewMachinePairOfferList builds a MachinePairOfferList; a zero MachinePairOffer in items is a defect.
func NewMachinePairOfferList(items []MachinePairOffer) MachinePairOfferList {
	for _, item := range items {
		if item.runtime == (RuntimeName{}) {
			defect.Raise("launch.NewMachinePairOfferList", "a zero MachinePairOffer")
		}
	}
	return MachinePairOfferList{machinePairOfferList: slices.Clone(items)}
}

// UnhealthyPairList is an ordered collection of actively failing (runtime, channel) pairs on a computer.
// The zero UnhealthyPairList is empty.
type UnhealthyPairList struct{ unhealthyPairList []UnhealthyPair }

// NewUnhealthyPairList builds an UnhealthyPairList; a zero UnhealthyPair in items is a defect.
func NewUnhealthyPairList(items []UnhealthyPair) UnhealthyPairList {
	for _, item := range items {
		if item.channel == (ChannelName{}) {
			defect.Raise("launch.NewUnhealthyPairList", "a zero UnhealthyPair")
		}
	}
	return UnhealthyPairList{unhealthyPairList: slices.Clone(items)}
}

// MachineFactList is an ordered collection of computer readiness facts. The zero MachineFactList is empty.
type MachineFactList struct{ machineFactList []MachineFact }

// NewMachineFactList builds a MachineFactList; a zero MachineFact in items is a defect.
func NewMachineFactList(items []MachineFact) MachineFactList {
	for _, item := range items {
		if item.online == (MachineStatus{}) {
			defect.Raise("launch.NewMachineFactList", "a zero MachineFact")
		}
	}
	return MachineFactList{machineFactList: slices.Clone(items)}
}

// PresetDeclList is an ordered collection of tier presets. The zero PresetDeclList is empty.
type PresetDeclList struct{ presetDeclList []PresetDecl }

// NewPresetDeclList builds a PresetDeclList; a zero PresetDecl in items is a defect.
func NewPresetDeclList(items []PresetDecl) PresetDeclList {
	for _, item := range items {
		if item.name == (PresetName{}) {
			defect.Raise("launch.NewPresetDeclList", "a zero PresetDecl")
		}
	}
	return PresetDeclList{presetDeclList: slices.Clone(items)}
}

// NoticeList is an ordered collection of non-blocking notices produced during resolution. The zero NoticeList is empty.
type NoticeList struct{ noticeList []ResolutionNotice }

// NewNoticeList builds a NoticeList; a zero ResolutionNotice in items is a defect.
func NewNoticeList(items []ResolutionNotice) NoticeList {
	for _, item := range items {
		if item.kind == (NoticeKind{}) {
			defect.Raise("launch.NewNoticeList", "a zero ResolutionNotice")
		}
	}
	return NoticeList{noticeList: slices.Clone(items)}
}

// IsEmpty reports whether l holds no notices.
func (l NoticeList) IsEmpty() bool { return len(l.noticeList) == 0 }

// NoticeListVisitor is told each ResolutionNotice in order.
type NoticeListVisitor interface {
	VisitNoticeItem(notice ResolutionNotice)
}

// Accept tells v each notice in order.
func (l NoticeList) Accept(v NoticeListVisitor) {
	for _, item := range l.noticeList {
		v.VisitNoticeItem(item)
	}
}
