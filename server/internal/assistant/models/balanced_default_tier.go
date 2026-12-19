package models

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The balanced default preset: when the profile in use has a balanced tier (ModelTier.Balanced, paced, two or more
// candidates), an Agent start that names no preset, launcher, model, runtime or channel, and whose space sets no
// launcher or model, goes to that pool instead of the agent.new default. The pool's own pacing spreads the work and the
// pick is recorded as usual. A profile without a balanced tier, which is every profile until someone marks one, starts
// exactly as before.

// balancedTierPreference is the order tiers are tried in; any other balanced tier follows in name order.
var balancedTierPreference = []string{"dev", "standard", "coding", "core"}

// DefaultBalancedTier is the tier an untiered start joins in the profile in use, "" when it has no balanced tier.
func (c *Component) DefaultBalancedTier(ctx context.Context) string {
	p, _, err := c.ActiveModelProfile(ctx)
	if err != nil || p == nil {
		return ""
	}
	return balancedDefaultTierOf(p)
}

func balancedDefaultTierOf(p *ModelProfile) string {
	ok := func(name string) bool {
		t, found := p.Tiers[name]
		return found && workingBalancedPool(t)
	}
	for _, name := range balancedTierPreference {
		if ok(name) {
			return name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Tiers)) {
		if ok(name) {
			return name
		}
	}
	return ""
}

// autoBalancedPreset is the tier ResolveLaunch gives a draft that chose nothing itself; "" for a draft that named a
// preset, launcher, model, runtime or channel, a space that sets a launcher or model, a start that skips the model
// defaults, or a read-only side start outside task dispatch.
func (c *Component) autoBalancedPreset(ctx context.Context, req LaunchResolveReq, draft assistantwire.LaunchDraftInput, space assistantwire.LaunchDefaultsInput) string {
	for _, v := range []string{draft.Preset, draft.Launcher, draft.Model, draft.Runtime, draft.Channel, space.Launcher, space.Model} {
		if strings.TrimSpace(v) != "" {
			return ""
		}
	}
	if req.SkipModelDefaults || draft.ReadonlyWork && !req.TaskDispatch {
		return ""
	}
	return c.DefaultBalancedTier(ctx)
}

// workingBalancedPool reports whether t is a balanced pool that can work as one: marked balanced, paced, with two or
// more candidates. checkModelTiers refuses a tier marked balanced that is not, on every write path.
func workingBalancedPool(t ModelTier) bool {
	return t.Balanced && t.Policy() == assistantwire.CandidatePolicyPace && len(t.List()) >= 2
}

// keepBalanced reports whether an edit from a client that does not show balanced pools (the collaboration role editor,
// an older PUT without balanced) keeps previous's mark: only while the edited tier can still be one. An edit that makes
// it ordered or leaves one candidate ends the pool, as the client meant, rather than failing or storing a mark that does
// nothing.
func keepBalanced(edited, previous ModelTier) bool {
	edited.Balanced = previous.Balanced
	return workingBalancedPool(edited)
}
