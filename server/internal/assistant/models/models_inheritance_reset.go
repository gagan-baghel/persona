package models

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launcherkey"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

func (c *Component) inheritanceReset(ctx context.Context, p ModelPurpose, evaluated modelEvaluation, providers []ModelProvider) *assistantwire.ModelInheritanceReset {
	// The evaluator has already followed the parent and applied this purpose's model policy.
	// Clearing the row keeps its independently saved permission and configuration directory.
	p.Override = assistantwire.ModelBinding{PermissionMode: p.Override.PermissionMode, ConfigDir: p.Override.ConfigDir}
	p.Effective = EffectiveModel(p, evaluated.base, p.Override)
	p.Effective.PermissionMode = MergeModel(evaluated.permissionBase, p.Override).PermissionMode
	return c.describeOverrideReset(ctx, p, evaluated.from, evaluated.record.Role, providers)
}

func (c *Component) describeOverrideReset(ctx context.Context, p ModelPurpose, from string, role *supervisionRole, providers []ModelProvider) *assistantwire.ModelInheritanceReset {
	reset := &assistantwire.ModelInheritanceReset{
		TargetKind: assistantwire.ModelResetTargetKindPurpose,
		TargetID:   assistantwire.ModelPurposeID(p.modelParent),
	}
	if p.Kind == "plugin" {
		reset.TargetKind, reset.TargetID = assistantwire.ModelResetTargetKindPluginDefault, assistantwire.ModelPurposeID(p.ID)
	}
	provider := overrideProvider(p.Effective.Provider, providers)
	reset.Compatible, reset.ReasonCode = c.overrideCompatibility(ctx, &p, from, provider)
	if p.ID == PurposeSupervise && reset.ReasonCode == "" && role != nil && (role.Speed != "" || len(role.Fallbacks) != 0) {
		reset.ReasonCode = assistantwire.ModelResetReasonSupervisionDefaults
	}
	lang := c.RequestCtxLang(ctx)
	if reset.ReasonCode != "" {
		reset.Reason = Mc(lang, "reset_"+string(reset.ReasonCode))
	}
	supportsEffort := p.Kind == "launcher" || (p.Kind == "api" && provider.ID != "" && providerOffersAPIEffort(provider))
	if r := c.resolveBindingFacts(ctx, lang, p.ID, p.Name, p.Kind, p.modelParent, p.MachineID,
		p.Override, p.Effective, p.InheritedFrom, supportsEffort, providers, c.StoredLaunchers(ctx)); r != nil {
		reset.EffectiveResolved = assistantwire.ModelResetResolved{
			Provider: r.Provider, ProviderName: r.ProviderName, Model: r.Model, ModelName: r.ModelName, Effort: r.Effort,
		}
		if o := r.Orchestrator; o != nil {
			reset.EffectiveResolved.Orchestrator = &assistantwire.ModelResetOrchestrator{Planner: o.Planner, Executor: o.Executor}
		}
	}
	return reset
}

func overrideProvider(id string, providers []ModelProvider) ModelProvider {
	if i := slices.IndexFunc(providers, func(v ModelProvider) bool { return v.ID == id }); i >= 0 {
		return providers[i]
	}
	return ModelProvider{}
}

func (c *Component) validateClearedOverride(ctx context.Context, p ModelPurpose, binding, effective assistantwire.ModelBinding, providers []ModelProvider) error {
	if effective.Provider == "" && (p.ID == PurposeReviewPlan || p.ID == PurposeReviewCode) {
		return nil // the independent review settings can be disabled
	}
	ctx = c.withOverrideLauncherChecks(c.withInheritanceSnapshot(c.host.WithRequestDeviceMemo(ctx)))
	p.Override, p.Effective = binding, effective
	compatible, code := c.overrideCompatibility(ctx, &p, "", overrideProvider(effective.Provider, providers))
	if !compatible.Or(false) {
		return i18n.Err("assistant-models.reset_" + string(code))
	}
	return nil
}

// overrideCompatibility checks the proposed effective binding without making a model call or using quota health.
// It also fills the model actually used by the connection or launcher for the reset preview.
func (c *Component) overrideCompatibility(ctx context.Context, p *ModelPurpose, from string, provider ModelProvider) (compatible assistantwire.ModelResetCompatibility, reason assistantwire.ModelResetReason) {
	switch p.Kind {
	case "plugin":
		switch {
		case p.Effective.Provider != p.ID:
			compatible, reason = assistantwire.ModelResetCompatibilityFalse, assistantwire.ModelResetReasonConnectionIncompatible
		case provider.ID == "" || provider.Status != "":
			reason = assistantwire.ModelResetReasonPluginDefaultUnknown
		case p.Effective.Model != "" && !slices.ContainsFunc(provider.Models, func(m proto.ProviderModel) bool { return m.ID == p.Effective.Model }):
			compatible, reason = assistantwire.ModelResetCompatibilityFalse, assistantwire.ModelResetReasonConnectionIncompatible
		case p.Effective.Model != "" || provider.Model != "":
			p.Effective.Model = cmp.Or(p.Effective.Model, provider.Model)
			compatible = assistantwire.ModelResetCompatibilityTrue
		default:
			reason = assistantwire.ModelResetReasonPluginDefaultUnknown
		}
	case "api":
		api, err := c.apiConfig(ctx, p.Effective, false)
		switch {
		case err != nil:
			compatible, reason = assistantwire.ModelResetCompatibilityFalse, assistantwire.ModelResetReasonConnectionIncompatible
		case api.RunLauncher != "":
			compatible, reason = c.resetLauncherCompatibility(ctx, p, c.StoredLaunchers(ctx))
		default:
			p.Effective.Model = api.Model
			hasKey, err := c.hasSavedAPIKey(ctx, provider, api.ViaMachine)
			switch {
			case err != nil:
				reason = assistantwire.ModelResetReasonCapabilityUnknown
			case api.BaseURL != "" && api.Model != "" && hasKey:
				compatible = assistantwire.ModelResetCompatibilityTrue
			default:
				compatible, reason = assistantwire.ModelResetCompatibilityFalse, assistantwire.ModelResetReasonConnectionUnconfigured
			}
		}
	default:
		stored := c.StoredLaunchers(ctx)
		if p.MachineID == "" && !headlessPurpose(*p) && provider.ID != "" && c.ModelProviderCompatible(*p, provider, stored) {
			// The default for new Agents is selected before a computer is assigned.
			compatible = assistantwire.ModelResetCompatibilityTrue
		} else {
			compatible, reason = c.resetLauncherCompatibility(ctx, p, stored)
		}
	}
	if from == modelDesktopFallback && p.Override.Provider == "" {
		switch compatible {
		case assistantwire.ModelResetCompatibilityDefault:
			reason = assistantwire.ModelResetReasonDesktopFallbackUnknown
		case assistantwire.ModelResetCompatibilityTrue:
			reason = assistantwire.ModelResetReasonDesktopFallback
		}
	}
	return compatible, reason
}

func (c *Component) hasSavedAPIKey(ctx context.Context, p ModelProvider, via string) (bool, error) {
	name, managed := strings.CutPrefix(p.ID, "launcher.")
	if p.HasKey || !managed || via == "" {
		return p.HasKey, nil
	}
	keys, err := c.launcherMachineKeys(ctx)
	if err != nil {
		return false, err
	}
	return launcherkey.Sealed("", name, via, keys[name], c.host.SameMachine) != "", nil
}

func (c *Component) resetLauncherCompatibility(ctx context.Context, p *ModelPurpose, stored []StoredLauncher) (assistantwire.ModelResetCompatibility, assistantwire.ModelResetReason) {
	name, launcher := strings.CutPrefix(p.Effective.Provider, "launcher.")
	if p.Effective.Provider == "" || p.MachineID == "" {
		return assistantwire.ModelResetCompatibilityDefault, assistantwire.ModelResetReasonCapabilityUnknown
	}
	if !launcher {
		return assistantwire.ModelResetCompatibilityFalse, unsupportedResetLauncher(*p)
	}
	managed, isManaged := c.ManagedNamed(ctx, name)
	if isManaged && !c.usableOnAsking(ctx, managed, p.MachineID, false) {
		return assistantwire.ModelResetCompatibilityFalse, assistantwire.ModelResetReasonLauncherOutOfScope
	}
	// Use the target computer's merged snapshot, including its configured wrappers and managed provider precedence.
	l, found := c.overrideLauncher(ctx, p.MachineID, name, isManaged && managed.Kind == "api")
	if !found {
		return assistantwire.ModelResetCompatibilityDefault, assistantwire.ModelResetReasonCapabilityUnknown
	}
	p.Effective.Model = cmp.Or(p.Effective.Model, l.Model)
	agent := cmp.Or(l.AgentType, l.Agent)
	if !c.ModelLauncherCompatible(*p, l, stored) || (p.ID == PurposeLarkAgent && !larkAgentLauncherAllowed(l, true, agent)) {
		return assistantwire.ModelResetCompatibilityFalse, unsupportedResetLauncher(*p)
	}
	if !PermissionModeSupportedForPurpose(p.ID, agent, l.PermissionModes, p.Override.PermissionMode) {
		return assistantwire.ModelResetCompatibilityFalse, assistantwire.ModelResetReasonPermissionModeUnsupported
	}
	return assistantwire.ModelResetCompatibilityTrue, ""
}

type overrideLauncherChecksKey struct{}

// A write or explicit dry run rechecks each online target once. A catalog GET has no such reader and uses saved facts.
func (c *Component) withOverrideLauncherChecks(ctx context.Context) context.Context {
	return context.WithValue(ctx, overrideLauncherChecksKey{}, make(map[string]MachineLauncherListing))
}

func (c *Component) overrideLauncher(ctx context.Context, machine, name string, managedAPI bool) (assistantwire.ConfiguredLauncher, bool) {
	checks, recheck := ctx.Value(overrideLauncherChecksKey{}).(map[string]MachineLauncherListing)
	device, _ := c.host.Device(ctx, machine)
	if !recheck || !device.Online || managedAPI {
		// Managed Antigravity settings alone cannot establish the companion's capabilities.
		if l, ok := c.ManagedNamed(ctx, name); ok && l.Kind != "api" && l.AgentType() == "agy" {
			snapshot, _ := inheritanceSnapshotFrom(ctx)
			if !slices.ContainsFunc(snapshot.on(machine), func(l proto.Launcher) bool { return l.Name == name || l.Agent == "agy" }) {
				return assistantwire.ConfiguredLauncher{}, false
			}
		}
		return c.TargetMachineLauncher(ctx, machine, name)
	}
	listing, read := checks[machine]
	if !read {
		call, cancel := context.WithTimeout(WithLauncherRefresh(ctx), 10*time.Second)
		listing, _ = c.machineLauncherListing(call, machine, "")
		cancel()
		checks[machine] = listing
	}
	if listing.Launchers != nil {
		list, _ := c.MachineLaunchersFrom(WithUnhidden(ctx, name), machine, listing, false)
		return c.targetFromLaunchers(ctx, machine, name, c.pickerLaunchersFrom(ctx, machine, list))
	}
	if name == "claude" && device.ClaudeVersion != "" {
		// Older nodes can report their Claude Code installation without providing a launcher list.
		return c.TargetMachineLauncher(ctx, machine, name)
	}
	return assistantwire.ConfiguredLauncher{}, false
}

func unsupportedResetLauncher(p ModelPurpose) assistantwire.ModelResetReason {
	switch p.ID {
	case kb.PurposeMeetingRoom:
		return assistantwire.ModelResetReasonMeetingGuestIsolationRequired
	case PurposeAgent:
		return assistantwire.ModelResetReasonInboxLauncherUnsupported
	case PurposeLarkAgent:
		return assistantwire.ModelResetReasonLarkLauncherUnsupported
	}
	if p.Kind == "api" {
		return assistantwire.ModelResetReasonConnectionIncompatible
	}
	return assistantwire.ModelResetReasonHeadlessLauncherUnsupported
}
