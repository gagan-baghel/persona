package cardpolicy

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Ledger category ids mirror the root card ledger's six decision kinds plus the
// subscribed bucket.
const (
	ledgerCatDirection  = 1
	ledgerCatInPerson   = 6
	ledgerCatSubscribed = 7
)

// GateClass derives the default decision-rights gate class from a server-assigned
// card source and notification metadata (never from untrusted model self-report).
// override is the server-stamped gate class when overrideValid is true. category is
// the source's ledger category; kind/level are the notification kind and urgency;
// toolName is the input card's tool (empty when there is no interaction).
func GateClass(source string, category int, override assistantwire.PushGateClass, overrideValid bool, kind, level, toolName string) assistantwire.PushGateClass {
	if overrideValid {
		return override
	}
	if category >= ledgerCatDirection && category <= ledgerCatInPerson {
		return assistantwire.PushGateDecision
	}
	if source == "ask_user" || kind == assistantwire.NotifyDecide {
		return assistantwire.PushGateDecision
	}
	if kind == assistantwire.NotifyInput && toolName == "ask_user" {
		return assistantwire.PushGateDecision
	}
	if category == ledgerCatSubscribed || kind == assistantwire.NotifyDone || kind == assistantwire.NotifyHealthWater {
		return assistantwire.PushGateSubscribed
	}
	if level == assistantwire.LevelP0 || kind == assistantwire.NotifyReply {
		return assistantwire.PushGateUrgent
	}
	return assistantwire.PushGateSilent
}

// SourceGateClass is the canonical per-source default gate class with no notification metadata and no server override:
// it maps every baseline source exactly as the root's cardCategoryOf + cardGateClass did at the merge base. A source in
// ledger categories 1-6 is a decision; ask_user is a decision even though its category is 0; category 7 is subscribed;
// every other category-0 source is silent. weekly_review is category 7 and therefore subscribed.
func SourceGateClass(source string) assistantwire.PushGateClass {
	return GateClass(source, CategoryOf(source), "", false, "", "", "")
}
