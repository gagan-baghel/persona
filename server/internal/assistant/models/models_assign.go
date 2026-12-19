package models

import (
	"context"

	"github.com/nwverse/persona/server/internal/i18n"
)

// assign (POST /api/v1/launchers, docs/assistant/onboarding.md 5.4): a provider added in the onboarding becomes what the main chat and
// new Agents run on, but only where nobody has chosen anything yet; a choice the user made is never replaced.

// AssignablePurposes are the categories assign may set: the two that run Claude Code on a computer.
var AssignablePurposes = []string{"assistant", "agent.new"}

// Why assign left a category as it was.
const (
	KeptCustomized   = "customized"   // someone chose its model (here, or the main chat's launcher in Settings › Assistant)
	KeptIncompatible = "incompatible" // the category cannot run on the provider
	KeptFailed       = "failed"       // reading or writing the configuration failed
)

// KeptPurpose is a category assign left as it was, and why.
type KeptPurpose struct {
	Purpose string `json:"purpose"`
	Reason  string `json:"reason"`
}

// AssignIfDefault puts each of ids on provider while it is still at its default, under the configuration's lock.
func (c *Component) AssignIfDefault(ctx context.Context, provider string, ids []string) ([]string, []KeptPurpose) {
	assigned, kept := []string{}, []KeptPurpose{}
	c.models.Mu.Lock()
	defer c.models.Mu.Unlock()
	stored, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		c.host.Logf("launchers: read providers before assignment: %v", err)
		for _, id := range ids {
			kept = append(kept, KeptPurpose{Purpose: id, Reason: KeptFailed})
		}
		return assigned, kept
	}
	ctx = WithManagedSnapshot(ctx, stored)
	providers := c.ModelProviders(ctx)
	for _, id := range ids {
		reason, err := c.assignOne(ctx, id, provider, providers)
		if err != nil {
			c.host.Logf("launchers: assign %s to %s: %v", id, provider, err)
			reason = KeptFailed
		}
		if reason != "" {
			kept = append(kept, KeptPurpose{Purpose: id, Reason: reason})
			continue
		}
		assigned = append(assigned, id)
	}
	return assigned, kept
}

// assignOne sets category id to provider if it is at its default: no model chosen for it and, for the main chat, the
// assistant's launcher still the built-in claude. The reason it was kept, else "".
func (c *Component) assignOne(ctx context.Context, id, provider string, providers []ModelProvider) (string, error) {
	p, err := c.ModelPurpose(ctx, id, providers)
	if err != nil {
		return "", err
	}
	if p.Override.Provider != "" || p.Override.Model != "" {
		return KeptCustomized, nil
	}
	base, _, err := c.ModelBaseline(ctx, p)
	if err != nil {
		return "", err
	}
	if base.Provider != LauncherProvider("claude") {
		return KeptCustomized, nil
	}
	b := p.Override
	b.Provider, b.Effort = provider, "" // a provider's model and effort are its own (patchModel)
	if err := c.ValidateModel(ctx, p, MergeModel(base, b), providers); err != nil {
		c.host.Logf("launchers: assign %s to %s: %s", id, provider, i18n.Localize(err, i18n.En))
		return KeptIncompatible, nil
	}
	if err := c.SaveModelRecord(ctx, id, p.Revision, b); err != nil {
		return "", err
	}
	return "", nil
}
