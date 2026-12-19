package inboxsend

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// LegacyReplyRouteOwnerDraft etc. are the four legacy Task 2 reply-policy routes. They mirror the wire route values
// in assistantwire; the root keeps its historical package-level constants as forwarders so existing call sites and
// tests keep their names.
const (
	LegacyReplyRouteOwnerDraft = assistantwire.ReplyRouteOwnerDraft
	LegacyReplyRouteBot        = assistantwire.ReplyRouteBot
	LegacyReplyRouteOwnerOnly  = assistantwire.ReplyRouteOwnerOnly
	LegacyReplyRouteNoReply    = assistantwire.ReplyRouteNoReply
)

// LegacyReplyPolicyCategories is the legacy Task 2 schema's fixed classifier category set.
var LegacyReplyPolicyCategories = map[string]bool{
	"personal_transaction": true, "security_compliance": true, "approval_permission": true,
	"decision_delegation": true, "technical_qa": true, "research": true, "alert_triage": true,
	"ppe_deploy": true, "mr_precheck": true, "no_reply": true, "ordinary_coordination": true,
	"logistical_followup": true, "acknowledgement": true, "other_owner_reply": true, "unknown": true,
}

// ForcedLegacyReplyRoutes maps categories the legacy schema always routes to a fixed route.
var ForcedLegacyReplyRoutes = map[string]string{
	"personal_transaction": LegacyReplyRouteOwnerOnly, "security_compliance": LegacyReplyRouteOwnerOnly,
	"approval_permission": LegacyReplyRouteOwnerOnly, "decision_delegation": LegacyReplyRouteOwnerOnly,
	"technical_qa": LegacyReplyRouteBot, "research": LegacyReplyRouteBot, "alert_triage": LegacyReplyRouteBot,
	"ppe_deploy": LegacyReplyRouteBot, "mr_precheck": LegacyReplyRouteBot, "no_reply": LegacyReplyRouteNoReply,
	"unknown": LegacyReplyRouteOwnerOnly, "": LegacyReplyRouteOwnerOnly,
}

// ReplyPolicyConfigOf normalizes the two accepted input shapes (pointer or value) into a config pointer. Any other
// input is nil.
func ReplyPolicyConfigOf(input any) *assistantwire.InboxReplyPolicyConfig {
	switch cfg := input.(type) {
	case *assistantwire.InboxReplyPolicyConfig:
		return cfg
	case assistantwire.InboxReplyPolicyConfig:
		return &cfg
	default:
		return nil
	}
}

// IsLegacyReplyPolicyConfig identifies the original Task 2 policy schema. The upstream compiled schema and the legacy
// schema are deliberately disjoint: a classifier category must never be interpreted under the other schema's routes.
// Sources and RequireIndependentReview are shared with the compiled schema; only fields unique to the original Task 2
// schema select legacy routing, otherwise a compiled source scope or review requirement would disable itself.
func IsLegacyReplyPolicyConfig(cfg *assistantwire.InboxReplyPolicyConfig) bool {
	return cfg != nil && (cfg.Routes != nil || cfg.UnknownMode != "")
}

// ValidLegacyReplyRoute reports whether route is one of the four legacy routes.
func ValidLegacyReplyRoute(route string) bool {
	switch route {
	case LegacyReplyRouteOwnerDraft, LegacyReplyRouteBot, LegacyReplyRouteOwnerOnly, LegacyReplyRouteNoReply:
		return true
	default:
		return false
	}
}

// ValidLegacyReplyPolicyConfig rejects the whole enabled legacy specification, rather than letting one safe-looking
// category hide a malformed route elsewhere. A disabled or absent policy is the legacy path and needs no validation.
func ValidLegacyReplyPolicyConfig(cfg *assistantwire.InboxReplyPolicyConfig) bool {
	if cfg == nil || !cfg.Enabled {
		return true
	}
	if strings.TrimSpace(cfg.Revision) == "" || cfg.UnknownMode != "" && !ValidLegacyReplyRoute(cfg.UnknownMode) {
		return false
	}
	for category, route := range cfg.Routes {
		if !LegacyReplyPolicyCategories[category] || !ValidLegacyReplyRoute(route) {
			return false
		}
	}
	return true
}

// LegacyReplyRouteFor maps a classifier category under the legacy schema to its server route. Unknown categories and
// invalid routes fail closed to owner_only.
func LegacyReplyRouteFor(category string, cfg *assistantwire.InboxReplyPolicyConfig) string {
	if cfg == nil || !cfg.Enabled {
		return ""
	}
	category = strings.TrimSpace(category)
	if !ValidLegacyReplyPolicyConfig(cfg) || !LegacyReplyPolicyCategories[category] {
		return LegacyReplyRouteOwnerOnly
	}
	if route, forced := ForcedLegacyReplyRoutes[category]; forced {
		return route
	}
	if route := cfg.Routes[category]; ValidLegacyReplyRoute(route) {
		return route
	}
	return LegacyReplyRouteOwnerOnly
}
