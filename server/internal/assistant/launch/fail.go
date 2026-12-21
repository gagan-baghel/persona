package launch

import (
	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// Fail is every failure launch returns. The zero Fail is nil; no operation returns it as a failure.
type Fail interface {
	fail.Fail
	launchFail()
}

// --- Sealed concrete failure structs ---

type invalidFailure struct{ fail.Invalids }

func (invalidFailure) launchFail() {}

type modelNotFoundFailure struct {
	fail.Absence
	query        ModelQuery
	available    ModelOfferList
	alternatives ExecAlternativeList
}

func (modelNotFoundFailure) launchFail() {}

type modelAmbiguousFailure struct {
	fail.Conflict
	query        ModelQuery
	candidates   ModelIDList
	available    ModelOfferList
	alternatives ExecAlternativeList
}

func (modelAmbiguousFailure) launchFail() {}

type effortConflictFailure struct {
	fail.Conflict
	query          ModelQuery
	matched        ModelID
	suffixEffort   Effort
	explicitEffort Effort
}

func (effortConflictFailure) launchFail() {}

type effortUnsupportedFailure struct {
	fail.Refusal
	runtime   RuntimeName
	channel   ChannelName
	model     opt.Option[ModelID]
	machine   agentref.MachineID
	effort    Effort
	supported EffortList
}

func (effortUnsupportedFailure) launchFail() {}

type machineUnavailableFailure struct {
	fail.Refusal
	machine opt.Option[agentref.MachineID]
	reason  MachineBlock
}

func (machineUnavailableFailure) launchFail() {}

type runtimeUnavailableFailure struct {
	fail.Refusal
	machine      agentref.MachineID
	runtime      RuntimeName
	reason       RuntimeBlock
	alternatives ExecAlternativeList
}

func (runtimeUnavailableFailure) launchFail() {}

type channelUnavailableFailure struct {
	fail.Refusal
	machine      agentref.MachineID
	channel      ChannelName
	reason       ChannelBlock
	alternatives ExecAlternativeList
}

func (channelUnavailableFailure) launchFail() {}

type capabilityExceededFailure struct {
	fail.Refusal
	requested Capability
	ceiling   Capability
}

func (capabilityExceededFailure) launchFail() {}

type speedUnsupportedFailure struct {
	fail.Refusal
	runtime RuntimeName
	speed   Speed
}

func (speedUnsupportedFailure) launchFail() {}

type presetUnknownFailure struct {
	fail.Absence
	preset PresetName
}

func (presetUnknownFailure) launchFail() {}

type launcherUnknownFailure struct {
	fail.Absence
	launcher LauncherAlias
}

func (launcherUnknownFailure) launchFail() {}

// --- Failure detail closed sets and structured inspection ---

// FailureKind categorizes a launch failure structurally without inspecting raw error codes.
// The zero FailureKind is unset.
type FailureKind struct{ failureKind uint8 }

// FailureKindInvalid indicates malformed input or missing required fields.
func FailureKindInvalid() FailureKind { return FailureKind{failureKind: 1} }

// FailureKindModelNotFound indicates the requested model is not available on the target (machine, runtime, channel).
func FailureKindModelNotFound() FailureKind { return FailureKind{failureKind: 2} }

// FailureKindModelAmbiguous indicates the requested model name matched multiple distinct canonical models.
func FailureKindModelAmbiguous() FailureKind { return FailureKind{failureKind: 3} }

// FailureKindEffortConflict indicates the model name carried an effort suffix that disagreed with an explicit effort.
func FailureKindEffortConflict() FailureKind { return FailureKind{failureKind: 4} }

// FailureKindEffortUnsupported indicates the resolved runtime or model cannot use the requested effort.
func FailureKindEffortUnsupported() FailureKind { return FailureKind{failureKind: 5} }

// FailureKindMachineUnavailable indicates the target computer is unknown, offline, or no candidate computer is available.
func FailureKindMachineUnavailable() FailureKind { return FailureKind{failureKind: 6} }

// FailureKindRuntimeUnavailable indicates the runtime is unknown, not installed on the target computer, or cannot enforce readonly.
func FailureKindRuntimeUnavailable() FailureKind { return FailureKind{failureKind: 7} }

// FailureKindChannelUnavailable indicates the channel is unknown, not logged in, out of scope, not ready, or protocol-incompatible.
func FailureKindChannelUnavailable() FailureKind { return FailureKind{failureKind: 8} }

// FailureKindCapabilityExceeded indicates the explicitly requested capability exceeds the caller's proven ceiling.
func FailureKindCapabilityExceeded() FailureKind { return FailureKind{failureKind: 9} }

// FailureKindSpeedUnsupported indicates an explicit speed tier is not supported by the resolved runtime.
func FailureKindSpeedUnsupported() FailureKind { return FailureKind{failureKind: 10} }

// FailureKindPresetUnknown indicates the requested preset shortcut does not exist in facts.
func FailureKindPresetUnknown() FailureKind { return FailureKind{failureKind: 11} }

// FailureKindLauncherUnknown indicates an explicitly requested legacy launcher alias is unknown.
func FailureKindLauncherUnknown() FailureKind { return FailureKind{failureKind: 12} }

// FailureKindVisitor is told which kind of failure occurred.
type FailureKindVisitor interface {
	VisitFailureInvalid()
	VisitFailureModelNotFound()
	VisitFailureModelAmbiguous()
	VisitFailureEffortConflict()
	VisitFailureEffortUnsupported()
	VisitFailureMachineUnavailable()
	VisitFailureRuntimeUnavailable()
	VisitFailureChannelUnavailable()
	VisitFailureCapabilityExceeded()
	VisitFailureSpeedUnsupported()
	VisitFailurePresetUnknown()
	VisitFailureLauncherUnknown()
}

// Accept tells v which failure kind k holds; the zero FailureKind is a defect.
func (k FailureKind) Accept(v FailureKindVisitor) {
	switch k.failureKind {
	case 1:
		v.VisitFailureInvalid()
	case 2:
		v.VisitFailureModelNotFound()
	case 3:
		v.VisitFailureModelAmbiguous()
	case 4:
		v.VisitFailureEffortConflict()
	case 5:
		v.VisitFailureEffortUnsupported()
	case 6:
		v.VisitFailureMachineUnavailable()
	case 7:
		v.VisitFailureRuntimeUnavailable()
	case 8:
		v.VisitFailureChannelUnavailable()
	case 9:
		v.VisitFailureCapabilityExceeded()
	case 10:
		v.VisitFailureSpeedUnsupported()
	case 11:
		v.VisitFailurePresetUnknown()
	case 12:
		v.VisitFailureLauncherUnknown()
	default:
		defect.Raise("launch.FailureKind.Accept", "the zero FailureKind")
	}
}

// MachineBlock explains why placement could not select a computer. The zero MachineBlock is unset.
type MachineBlock struct{ machineBlock uint8 }

// MachineBlockUnknown means the named machine ID is not in facts.
func MachineBlockUnknown() MachineBlock { return MachineBlock{machineBlock: 1} }

// MachineBlockOffline means the named machine is offline.
func MachineBlockOffline() MachineBlock { return MachineBlock{machineBlock: 2} }

// MachineBlockNoCandidate means no online machine matched the pool or flexible placement.
func MachineBlockNoCandidate() MachineBlock { return MachineBlock{machineBlock: 3} }

// MachineBlockVisitor is told why a machine was unavailable.
type MachineBlockVisitor interface {
	VisitMachineUnknown()
	VisitMachineOffline()
	VisitMachineNoCandidate()
}

// Accept tells v why placement failed; the zero MachineBlock is a defect.
func (r MachineBlock) Accept(v MachineBlockVisitor) {
	switch r.machineBlock {
	case 1:
		v.VisitMachineUnknown()
	case 2:
		v.VisitMachineOffline()
	case 3:
		v.VisitMachineNoCandidate()
	default:
		defect.Raise("launch.MachineBlock.Accept", "the zero MachineBlock")
	}
}

// RuntimeBlock explains why a runtime could not be used. The zero RuntimeBlock is unset.
type RuntimeBlock struct{ runtimeBlock uint8 }

// RuntimeBlockUnknown means no runtime declaration exists.
func RuntimeBlockUnknown() RuntimeBlock { return RuntimeBlock{runtimeBlock: 1} }

// RuntimeBlockNotInstalled means the target computer does not have the runtime installed.
func RuntimeBlockNotInstalled() RuntimeBlock { return RuntimeBlock{runtimeBlock: 2} }

// RuntimeBlockReadonlyUnsupported means the runtime cannot run enforced read-only under current policy.
func RuntimeBlockReadonlyUnsupported() RuntimeBlock { return RuntimeBlock{runtimeBlock: 3} }

// RuntimeBlockVisitor is told why a runtime was blocked.
type RuntimeBlockVisitor interface {
	VisitRuntimeUnknown()
	VisitRuntimeNotInstalled()
	VisitRuntimeReadonlyUnsupported()
}

// Accept tells v why a runtime failed; the zero RuntimeBlock is a defect.
func (r RuntimeBlock) Accept(v RuntimeBlockVisitor) {
	switch r.runtimeBlock {
	case 1:
		v.VisitRuntimeUnknown()
	case 2:
		v.VisitRuntimeNotInstalled()
	case 3:
		v.VisitRuntimeReadonlyUnsupported()
	default:
		defect.Raise("launch.RuntimeBlock.Accept", "the zero RuntimeBlock")
	}
}

// ChannelBlock explains why a channel could not be used on a computer. The zero ChannelBlock is unset.
type ChannelBlock struct{ channelBlock uint8 }

// ChannelBlockUnknown means no channel declaration exists.
func ChannelBlockUnknown() ChannelBlock { return ChannelBlock{channelBlock: 1} }

// ChannelBlockNotLoggedIn means the channel is in neutral not-logged-in state on this computer.
func ChannelBlockNotLoggedIn() ChannelBlock { return ChannelBlock{channelBlock: 2} }

// ChannelBlockOutOfScope means a managed channel is out of scope for this computer.
func ChannelBlockOutOfScope() ChannelBlock { return ChannelBlock{channelBlock: 3} }

// ChannelBlockNotReady means a native or shell channel is not present on this computer.
func ChannelBlockNotReady() ChannelBlock { return ChannelBlock{channelBlock: 4} }

// ChannelBlockIncompatible means the runtime and channel share no compatible wire protocol.
func ChannelBlockIncompatible() ChannelBlock { return ChannelBlock{channelBlock: 5} }

// ChannelBlockUnhealthy means the selected pair has an active failure.
func ChannelBlockUnhealthy() ChannelBlock { return ChannelBlock{channelBlock: 6} }

// ChannelBlockVisitor is told why a channel was blocked.
type ChannelBlockVisitor interface {
	VisitChannelUnknown()
	VisitChannelNotLoggedIn()
	VisitChannelOutOfScope()
	VisitChannelNotReady()
	VisitChannelIncompatible()
	VisitChannelUnhealthy()
}

// Accept tells v why a channel failed; the zero ChannelBlock is a defect.
func (r ChannelBlock) Accept(v ChannelBlockVisitor) {
	switch r.channelBlock {
	case 1:
		v.VisitChannelUnknown()
	case 2:
		v.VisitChannelNotLoggedIn()
	case 3:
		v.VisitChannelOutOfScope()
	case 4:
		v.VisitChannelNotReady()
	case 5:
		v.VisitChannelIncompatible()
	case 6:
		v.VisitChannelUnhealthy()
	default:
		defect.Raise("launch.ChannelBlock.Accept", "the zero ChannelBlock")
	}
}

// ModelRefusalCatalog is the capped available model list (at most 8 shown, plus remaining overflow count)
// attached to model-matching failures. The zero ModelRefusalCatalog is empty.
type ModelRefusalCatalog struct {
	shown    ModelOfferList
	overflow Count
}

// ModelRefusalCatalogVisitor is told the shown model offers and the overflow count beyond the 8-item cap.
type ModelRefusalCatalogVisitor interface {
	VisitModelRefusalCatalog(shown ModelOfferList, overflow Count)
}

// Accept tells v the capped available offers and overflow count.
func (c ModelRefusalCatalog) Accept(v ModelRefusalCatalogVisitor) {
	v.VisitModelRefusalCatalog(c.shown, c.overflow)
}

func capRefusalOffers(all ModelOfferList) ModelRefusalCatalog {
	if len(all.modelOfferList) <= maxRefusalModels {
		return ModelRefusalCatalog{shown: all, overflow: Count{count: 0}}
	}
	return ModelRefusalCatalog{
		shown:    ModelOfferList{modelOfferList: all.modelOfferList[:maxRefusalModels]},
		overflow: Count{count: len(all.modelOfferList) - maxRefusalModels},
	}
}

// FailureDetail is the structured view of any launch Fail, carrying candidate models, the target catalog
// (capped at 8 with overflow), and up to 3 alternative (runtime, channel) pairs for adapters to render.
// The zero FailureDetail is unset; only InspectFailure makes one.
type FailureDetail struct {
	kind           FailureKind
	query          opt.Option[ModelQuery]
	candidates     ModelIDList
	refusalCatalog ModelRefusalCatalog
	alternatives   ExecAlternativeList
	machine        opt.Option[agentref.MachineID]
	runtime        opt.Option[RuntimeName]
	channel        opt.Option[ChannelName]
	machineReason  opt.Option[MachineBlock]
	runtimeReason  opt.Option[RuntimeBlock]
	channelReason  opt.Option[ChannelBlock]
	requestedCap   opt.Option[Capability]
	ceilingCap     opt.Option[Capability]
	requestedEff   opt.Option[Effort]
	supportedEffs  EffortList
	requestedSpeed opt.Option[Speed]
}

// FailureDetailVisitor is told the structured details of a launch failure.
type FailureDetailVisitor interface {
	VisitFailureSummary(
		kind FailureKind,
		query opt.Option[ModelQuery],
		candidates ModelIDList,
		alternatives ExecAlternativeList,
	)
	VisitFailureContext(
		refusalCatalog ModelRefusalCatalog,
		machine opt.Option[agentref.MachineID],
		runtime opt.Option[RuntimeName],
		channel opt.Option[ChannelName],
	)
	VisitFailureConstraints(
		machineReason opt.Option[MachineBlock],
		runtimeReason opt.Option[RuntimeBlock],
		channelReason opt.Option[ChannelBlock],
		requestedCap opt.Option[Capability],
	)
	VisitFailureLimits(
		ceilingCap opt.Option[Capability],
		requestedEff opt.Option[Effort],
		supportedEffs EffortList,
		requestedSpeed opt.Option[Speed],
	)
}

// Accept tells v the structured details of d; the zero FailureDetail is a defect.
func (d FailureDetail) Accept(v FailureDetailVisitor) {
	if d.kind == (FailureKind{}) {
		defect.Raise("launch.FailureDetail.Accept", "the zero FailureDetail")
	}
	v.VisitFailureSummary(d.kind, d.query, d.candidates, d.alternatives)
	v.VisitFailureContext(d.refusalCatalog, d.machine, d.runtime, d.channel)
	v.VisitFailureConstraints(d.machineReason, d.runtimeReason, d.channelReason, d.requestedCap)
	v.VisitFailureLimits(d.ceilingCap, d.requestedEff, d.supportedEffs, d.requestedSpeed)
}

// InspectFailure extracts the structured FailureDetail from any launch Fail; a nil Fail is a defect.
func InspectFailure(f Fail) FailureDetail {
	if f == nil {
		defect.Raise("launch.InspectFailure", "a nil Fail")
	}
	switch x := f.(type) {
	case invalidFailure:
		return FailureDetail{kind: FailureKindInvalid()}
	case modelNotFoundFailure:
		return FailureDetail{
			kind:           FailureKindModelNotFound(),
			query:          opt.Some(x.query),
			refusalCatalog: capRefusalOffers(x.available),
			alternatives:   x.alternatives,
		}
	case modelAmbiguousFailure:
		return FailureDetail{
			kind:           FailureKindModelAmbiguous(),
			query:          opt.Some(x.query),
			candidates:     x.candidates,
			refusalCatalog: capRefusalOffers(x.available),
			alternatives:   x.alternatives,
		}
	case effortConflictFailure:
		return FailureDetail{
			kind:         FailureKindEffortConflict(),
			query:        opt.Some(x.query),
			candidates:   ModelIDList{modelIDList: []ModelID{x.matched}},
			requestedEff: opt.Some(x.explicitEffort),
			supportedEffs: EffortList{effortList: []Effort{
				x.suffixEffort,
			}},
		}
	case effortUnsupportedFailure:
		model := opt.None[ModelQuery]()
		if !x.model.IsNone() {
			model = opt.Some(ModelQuery{modelQuery: unwrapModelID(x.model).modelID})
		}
		return FailureDetail{
			kind:          FailureKindEffortUnsupported(),
			query:         model,
			runtime:       opt.Some(x.runtime),
			channel:       opt.Some(x.channel),
			machine:       opt.Some(x.machine),
			requestedEff:  opt.Some(x.effort),
			supportedEffs: x.supported,
		}
	case machineUnavailableFailure:
		return FailureDetail{
			kind:          FailureKindMachineUnavailable(),
			machine:       x.machine,
			machineReason: opt.Some(x.reason),
		}
	case runtimeUnavailableFailure:
		return FailureDetail{
			kind:          FailureKindRuntimeUnavailable(),
			machine:       opt.Some(x.machine),
			runtime:       opt.Some(x.runtime),
			runtimeReason: opt.Some(x.reason),
			alternatives:  x.alternatives,
		}
	case channelUnavailableFailure:
		return FailureDetail{
			kind:          FailureKindChannelUnavailable(),
			machine:       opt.Some(x.machine),
			channel:       opt.Some(x.channel),
			channelReason: opt.Some(x.reason),
			alternatives:  x.alternatives,
		}
	case capabilityExceededFailure:
		return FailureDetail{
			kind:         FailureKindCapabilityExceeded(),
			requestedCap: opt.Some(x.requested),
			ceilingCap:   opt.Some(x.ceiling),
		}
	case speedUnsupportedFailure:
		return FailureDetail{
			kind:           FailureKindSpeedUnsupported(),
			runtime:        opt.Some(x.runtime),
			requestedSpeed: opt.Some(x.speed),
		}
	case presetUnknownFailure:
		return FailureDetail{
			kind:  FailureKindPresetUnknown(),
			query: opt.Some(ModelQuery{modelQuery: x.preset.presetName}),
		}
	case launcherUnknownFailure:
		return FailureDetail{
			kind:  FailureKindLauncherUnknown(),
			query: opt.Some(ModelQuery{modelQuery: x.launcher.launcherAlias}),
		}
	default:
		defect.Raise("launch.InspectFailure", "unknown launch.Fail implementation")
		return FailureDetail{}
	}
}
