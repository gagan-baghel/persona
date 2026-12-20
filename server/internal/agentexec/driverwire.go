package agentexec

import (
	"github.com/nwverse/persona/server/internal/proto"
)

// ToWire projects the read-only descriptor onto the additive client wire DTO
// (proto.DriverDescriptorWire). The direction is one-way: the contract never
// imports a node, assistant or hub package, and proto never imports this
// package. Every nested value is copied into a fresh wire tree so the result
// cannot alias the registry's stored descriptor.
func (d DriverDescriptor) ToWire() proto.DriverDescriptorWire {
	w := proto.DriverDescriptorWire{
		Version:     d.Version,
		Family:      proto.DriverFamily(d.Identity.Family),
		Protocol:    proto.DriverProtocol(d.Identity.Protocol),
		ExtID:       proto.DriverExtID(d.Identity.ExtID),
		RuntimeID:   proto.DriverRuntimeID(d.Identity.RuntimeID),
		DisplayName: d.Presentation.DisplayName,
		Aliases:     slicesClone(d.Presentation.Aliases),
		SearchTerms: slicesClone(d.Presentation.SearchTerms),
	}
	if ic := iconWire(d.Presentation.Icon); ic != nil {
		w.Icon = ic
	}
	if d.Presentation.Brand != (Brand{}) {
		w.Brand = &proto.DriverBrandWire{Accent: d.Presentation.Brand.Accent, Glyph: d.Presentation.Brand.Glyph}
	}

	v := d.Vocabulary
	w.PermissionModes = toWireSlice(v.PermissionModes, func(m PermissionMode) proto.DriverPermissionMode {
		return proto.DriverPermissionMode(m)
	})
	w.RefusesStartPermissionModes = v.RefusesStartPermissionModes
	w.ChatPermissionModes = toWireSlice(v.ChatPermissionModes, func(m PermissionMode) proto.DriverPermissionMode {
		return proto.DriverPermissionMode(m)
	})
	w.InboxPermissionModes = toWireSlice(v.InboxPermissionModes, func(m PermissionMode) proto.DriverPermissionMode {
		return proto.DriverPermissionMode(m)
	})
	w.EffortLevels = toWireSlice(v.EffortLevels, func(e EffortLevel) proto.DriverEffortLevel {
		return proto.DriverEffortLevel(e)
	})
	w.DefaultEffort = proto.DriverEffortLevel(v.DefaultEffort)
	w.AllowAutoEffort = v.AllowAutoEffort
	if mm := modeMappingWire(v.ModeMapping); mm != nil {
		w.ModeMapping = mm
	}

	u := d.Uses
	w.Uses = &proto.DriverUsesWire{
		InteractiveSession: u.InteractiveSession,
		HostedAssistant:    u.HostedAssistant,
		ModelInvocation:    u.ModelInvocation,
		ModelDiscovery:     u.ModelDiscovery,
		HealthProbe:        u.HealthProbe,
		TerminalPane:       u.TerminalPane,
		ResumeSession:      u.ResumeSession,
	}
	dp := d.Dispatch
	w.Dispatch = &proto.DriverDispatchWire{
		NativeInbox:           dp.NativeInbox,
		NativeReview:          dp.NativeReview,
		Companion:             dp.Companion,
		Headless:              dp.Headless,
		NeedsAssistantBackend: dp.NeedsAssistantBackend,
		ChatModes:             dp.ChatModes,
	}
	rt := d.Runtime
	w.Runtime = &proto.DriverRuntimeWire{
		WireProtocols:       slicesClone(rt.WireProtocols),
		EffortVia:           rt.EffortVia,
		LiveSwitch:          slicesClone(rt.LiveSwitch),
		ResumeAcrossChannel: rt.ResumeAcrossChannel,
		ModelFamilies:       slicesClone(rt.ModelFamilies),
		Managed:             rt.Managed,
	}
	b := d.Behaviors
	w.Behaviors = &proto.DriverBehaviorsWire{
		FirstMessageDirectStart: b.FirstMessageDirectStart,
		Rewind:                  b.Rewind,
		Fork:                    b.Fork,
		RunHere:                 b.RunHere,
		TerminalClaim:           b.TerminalClaim,
		TranscriptKinds: toWireSlice(b.TranscriptKinds, func(k TranscriptKind) proto.DriverTranscriptKind {
			return proto.DriverTranscriptKind(k)
		}),
		History:      b.History,
		Checkpoint:   b.Checkpoint,
		Assistant:    b.Assistant,
		ModelRun:     b.ModelRun,
		ModelCatalog: b.ModelCatalog,
		UsageReader:  b.UsageReader,
		HookInstall:  b.HookInstall,
	}
	w.Takeover = &proto.DriverTakeoverWire{Supported: d.Takeover.Supported, Kind: proto.DriverTakeoverKind(d.Takeover.Kind)}
	w.OriginAttestation = &proto.DriverOriginWire{
		InboxPolicy: d.OriginAttestation.InboxPolicy,
		Attestation: proto.DriverAttestation(d.OriginAttestation.Attestation),
	}
	w.GuestIsolation = d.GuestIsolation
	if d.Package != nil {
		w.Package = &proto.DriverPackageWire{
			Kind:    proto.DriverPackageKind(d.Package.Kind),
			Name:    d.Package.Name,
			Version: d.Package.Version,
			Path:    d.Package.Path,
		}
	}
	return w
}

func iconWire(in IconRef) *proto.DriverIconWire {
	if in.Kind == "" && in.Key == "" && in.Path == "" {
		return nil
	}
	return &proto.DriverIconWire{Kind: proto.DriverIconKind(in.Kind), Key: in.Key, Path: in.Path}
}

func modeMappingWire(in ModeMapping) *proto.DriverModeMappingWire {
	if len(in.Permission) == 0 && len(in.Effort) == 0 {
		return nil
	}
	out := &proto.DriverModeMappingWire{
		Permission: make(map[proto.DriverPermissionMode]string, len(in.Permission)),
		Effort:     make(map[proto.DriverEffortLevel]string, len(in.Effort)),
	}
	for k, v := range in.Permission {
		out.Permission[proto.DriverPermissionMode(k)] = v
	}
	for k, v := range in.Effort {
		out.Effort[proto.DriverEffortLevel(k)] = v
	}
	return out
}

func toWireSlice[S ~string, D ~string](in []S, conv func(S) D) []D {
	if len(in) == 0 {
		return nil
	}
	out := make([]D, len(in))
	for i, v := range in {
		out[i] = conv(v)
	}
	return out
}

func slicesClone[T any](in []T) []T {
	if len(in) == 0 {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}
