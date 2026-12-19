package extmgr

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
)

// ledgerGuardWait bounds the assistant's answer to a ledger check; no answer is no.
const ledgerGuardWait = 5 * time.Second

// ledgerGuard is the write gate's connector.LedgerGuard (docs/extensions/connectors.md "Write policies"): a connector
// action whose declared only effect is a managed rulebook's ledger runs without a card when the installed extension
// behind it holds assistant.entries.write by name and the calling conversation holds one of that rulebook's writer
// roles (the assistant answers: rulebooks.writer_check). The write the extension then relays is checked again
// (extensionRulebookCall, rulebookWriterFor). Anything else, or any doubt, is no: the card is shown as before.
func (h *Manager) ledgerGuard(ctx context.Context, action string, c connector.LetThrough) bool {
	if c.Kind != connector.ThroughLedger || c.Ledger != connectorwire.LedgerRulebook || c.Extension == "" || c.Resource == "" || c.Conversation == "" {
		return false
	}
	if h.extensions == nil || h.extensions.reg == nil || !h.extensions.reg.HubScopeGranted(c.Extension, extension.ScopeAssistantEntriesWrite) {
		return false
	}
	check, cancel := context.WithTimeout(ctx, ledgerGuardWait)
	defer cancel()
	res, err := buswire.Call(check, assistantCaller(h.callAssistant), assistantwire.RulebookWriterCheckMethod,
		assistantwire.RulebookWriterCheckParams{Rulebook: c.Resource, Conversation: c.Conversation})
	if err != nil {
		h.logf("write gate: ledger check for %s: %v", action, err)
		return false
	}
	if res.Allowed {
		h.logf("write gate: %s on rulebook %s ran without a card: the calling conversation is one of its writers", action, c.Resource)
	}
	return res.Allowed
}
