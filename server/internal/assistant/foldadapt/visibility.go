package foldadapt

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/wireids"
)

func normalizeVisibilityRule(rule assistantwire.ToolVisibilityRule) (assistantwire.ToolVisibilityRule, error) {
	normalize := func(names []string) ([]string, error) {
		if names == nil {
			return nil, nil
		}
		out := make([]string, 0, len(names))
		for _, name := range names {
			if name == "" || strings.ContainsFunc(name, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
			}) {
				return nil, fmt.Errorf("invalid MCP tool name %q", name)
			}
			out = append(out, compat.MCPToolIdentity(name))
		}
		slices.Sort(out)
		return slices.Compact(out), nil
	}
	var err error
	rule.Allowlist, err = normalize(rule.Allowlist)
	if err != nil {
		return rule, err
	}
	rule.Denylist, err = normalize(rule.Denylist)
	return rule, err
}

// NormalizeVisibility validates and canonicalizes persisted owner tool visibility policies.
func NormalizeVisibility(p *assistantwire.ToolVisibilityPolicies) error {
	for role, rule := range p.Roles {
		if !role.Valid() {
			return fmt.Errorf("unknown conversation role %q", role)
		}
		normalized, err := normalizeVisibilityRule(rule)
		if err != nil {
			return err
		}
		p.Roles[role] = normalized
	}
	seen := make(map[wireids.AgentRef]bool, len(p.Sessions))
	for i := range p.Sessions {
		entry := &p.Sessions[i]
		if entry.Machine == "" || entry.Session == "" ||
			strings.TrimSpace(entry.Machine.String()) != entry.Machine.String() ||
			strings.TrimSpace(entry.Session.String()) != entry.Session.String() {
			return errors.New("a session policy must name its machine and session")
		}
		if seen[entry.AgentRef] {
			return errors.New("duplicate MCP tool visibility session")
		}
		seen[entry.AgentRef] = true
		rule, err := normalizeVisibilityRule(entry.ToolVisibilityRule)
		if err != nil {
			return err
		}
		entry.ToolVisibilityRule = rule
	}
	return nil
}

// HasActiveRoleVisibility reports whether a role currently restricts its tool set.
func HasActiveRoleVisibility(policy *assistantwire.ToolVisibilityPolicies, now time.Time) bool {
	for _, rule := range policy.Roles {
		if ActiveVisibilityRule(rule, now) {
			return true
		}
	}
	return false
}

// ActiveVisibilityRule reports whether a rule filters tools at now.
func ActiveVisibilityRule(rule assistantwire.ToolVisibilityRule, now time.Time) bool {
	return (rule.Allowlist != nil || len(rule.Denylist) > 0) && (rule.ExpiresAt.IsZero() || now.Before(rule.ExpiresAt))
}

// ApplyVisibilityRule intersects active allowlists. All applicable allowlists must agree. Any matching denylist entry wins, including across scopes.
func ApplyVisibilityRule(d *assistantwire.ToolVisibilityDecision, rule assistantwire.ToolVisibilityRule, now time.Time) {
	if !ActiveVisibilityRule(rule, now) {
		return
	}
	d.Mode = assistantwire.ToolVisibilityCheck
	if rule.Allowlist != nil {
		if d.Allowlist == nil {
			d.Allowlist = slices.Clone(rule.Allowlist)
		} else {
			d.Allowlist = slices.DeleteFunc(d.Allowlist, func(name string) bool {
				return !slices.Contains(rule.Allowlist, name)
			})
		}
	}
	d.Denylist = append(d.Denylist, rule.Denylist...)
}
