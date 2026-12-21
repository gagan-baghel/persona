package extmgr

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

// Auto-allow rules (#30587, connector/autoallow.go, docs/protocol/protocol.md "Auto-allow rules"): a connector write's
// approval card offers "always allow" choices (autoAllowOptions), the owner's Allow with one picked makes the rule
// (grantAutoAllow) or, for an extension that keeps its own lease, runs the write with always_allow
// (connector.ApplyDelegatedAlwaysAllow). The rules sit with the per-chat ones (chat_rules.go): one store, one gate.
// Every rule made, dropped and every write a rule lets through is in the audit with the rule's id (approval_rule_id,
// chatRuleKey: the id the API gives).

const (
	auditConnectorAutoAllowRuleAdded = "connector_auto_allow_rule_added" // {approval_rule_id, action, scope, duration, interaction_id}
	auditConnectorAutoAllowed        = "connector_auto_allowed"          // {approval_rule_id, action}: a write a rule let through without a card
)

// autoAllowOptions are the "always allow" choices a card for a call of action name with args offers: none for a
// call a rule could never cover (a privacy review, a confirm-each or space conversation, a caller that is not the
// owner's assistant conversation, credential, money or irreversible actions and arguments, confirm_always, a
// hand-written rule that confirms or denies it). An extension that keeps its own lease (its schema takes
// always_allow) gets delegated choices; any other gets this conversation, and the target for 24h, 7d or until revoked
// when the call names one.
func (h *Manager) autoAllowOptions(ctx context.Context, by asker, name string, args json.RawMessage, privacyReview bool) []proto.AutoAllowOption {
	if privacyReview || h.connectors == nil || connector.ConfirmsEach(ctx) || inSpace(h.askerCwd(by)) || !connector.OwnerCallerOf(ctx) ||
		connector.HasRepeatedField(args) || connector.AutoAllowSensitiveArgs(args) || connector.AutoAllowKeptName(name) {
		return nil
	}
	if cc, _ := connector.CallContextOf(ctx); cc.ConversationID == "" {
		return nil
	}
	c := h.connectors.Owner(name)
	if c == nil {
		return nil
	}
	m := c.Manifest()
	if m.AlwaysConfirms(name) {
		return nil
	}
	if h.connectors.ActionTakesArg(name, connector.AutoAllowDelegateArg) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(args, &fields) != nil || fields[connector.AutoAllowDelegateArg] != nil {
			return nil
		}
		return []proto.AutoAllowOption{
			{Scope: connector.AutoAllowConversation, Duration: connector.AutoAllowWhileConversation, Delegated: true},
			{Scope: connector.AutoAllowToolTarget, Duration: connector.AutoAllowDay, Delegated: true},
			{Scope: connector.AutoAllowToolTarget, Duration: connector.AutoAllowWeek, Delegated: true},
			{Scope: connector.AutoAllowToolTarget, Duration: connector.AutoAllowForever, Delegated: true},
		}
	}
	if connector.AutoAllowBlocked(c.ID(), name) {
		return nil
	}
	if h.cfg != nil && len(h.cfg.ConnectorGate) > 0 {
		// A hand-written deny or confirm for this call wins over any rule of the user's: offer none.
		allowCheck := append(slices.Clone(h.cfg.ConnectorGate), connector.Rule{Connector: c.ID(), Action: name, Decision: connector.Allow})
		if connector.Decide(allowCheck, m, c.ID(), name, args) != connector.Allow {
			return nil
		}
	}
	opts := []proto.AutoAllowOption{{Scope: connector.AutoAllowConversation, Duration: connector.AutoAllowWhileConversation}}
	if field, value, ok := connector.AutoAllowTarget(m, name, args); ok {
		target := field + "=" + value
		for _, d := range []string{connector.AutoAllowDay, connector.AutoAllowWeek, connector.AutoAllowForever} {
			opts = append(opts, proto.AutoAllowOption{Scope: connector.AutoAllowToolTarget, Duration: d, Target: target})
		}
	}
	return opts
}

// autoAllowPick is the option r picked from offered, when the owner's own Allow on a device picked one the card offered.
func autoAllowPick(r proto.Resolution, offered []proto.AutoAllowOption) (proto.AutoAllowOption, bool) {
	if r.AlwaysAllow == nil || !r.UserAllowed() || r.Remembered || r.Late {
		return proto.AutoAllowOption{}, false
	}
	return r.AlwaysAllow.Offered(offered)
}

// applyDelegatedPick runs a card's write the owner allowed with pick: delegated, the write itself carries
// always_allow (the extension issues the lease); otherwise the caller runs the write as usual and then grantAutoAllow.
// handled is false when the caller should run the write itself.
func (h *Manager) applyDelegatedPick(ctx context.Context, connectorID, name string, args json.RawMessage, approvedPayloadHash string, verifyHash bool, pick proto.AutoAllowOption) (res proto.ToolResult, handled bool, err error) {
	if !pick.Delegated {
		return proto.ToolResult{}, false, nil
	}
	always, ok := connector.DelegatedAlwaysAllow(pick.Scope, pick.Duration)
	if !ok {
		return proto.ToolResult{}, false, nil
	}
	if verifyHash {
		res, err = h.connectors.ApplyDelegatedAlwaysAllowVerified(ctx, connectorID, name, args, approvedPayloadHash, always)
	} else {
		res, err = h.connectors.ApplyDelegatedAlwaysAllow(ctx, connectorID, name, args, always)
	}
	if err == nil {
		h.auditConnector(context.WithoutCancel(ctx), connectorID, auditConnectorAutoAllowRuleAdded, map[string]any{
			"action": name, "scope": pick.Scope, "duration": pick.Duration, "delegated": true, "source": "card",
		})
	}
	return res, true, err
}

// grantAutoAllow keeps the rule the owner's pick on card ix makes for the call it allowed (ctx is the original
// call's, restored: its verified conversation is the one a conversation rule holds in). A pick the call no longer fits
// (its target changed, it is no longer eligible) makes nothing.
func (h *Manager) grantAutoAllow(ctx context.Context, connectorID, name string, args json.RawMessage, ixID, summary string, pick proto.AutoAllowOption) {
	if pick.Delegated || h.connectors == nil {
		return
	}
	var field, value, conversation string
	switch pick.Scope {
	case connector.AutoAllowConversation:
		cc, _ := connector.CallContextOf(ctx)
		conversation = cc.ConversationID
	case connector.AutoAllowToolTarget:
		c := h.connectors.Owner(name)
		if c == nil {
			return
		}
		var ok bool
		field, value, ok = connector.AutoAllowTarget(c.Manifest(), name, args)
		if !ok || field+"="+value != pick.Target {
			h.logf("auto-allow: the target of %s no longer matches the card: no rule made", name)
			return
		}
	}
	rule, err := connector.AutoAllowRule(connectorID, name, pick.Scope, conversation, field, value, pick.Duration, connector.UserRuleNow().UTC())
	if err != nil {
		h.logf("auto-allow: no rule for %s: %v", name, err)
		return
	}
	rule.Interaction = ixID
	rule.Summary = cutRunes(cleanText(summary), sentSummaryMost)
	saveCtx := context.WithoutCancel(ctx)
	saved, _, err := h.saveChatRule(saveCtx, rule, true)
	if err != nil {
		h.logf("auto-allow: keep the rule for %s: %v", name, err)
		return
	}
	detail := map[string]any{
		"approval_rule_id": chatRuleKey(saved), "action": name, "scope": saved.Scope, "duration": saved.Duration,
		"interaction_id": ixID, "source": "card",
	}
	if !saved.ExpiresAt.IsZero() {
		detail["expires_at"] = saved.ExpiresAt
	}
	h.auditConnector(saveCtx, connectorID, auditConnectorAutoAllowRuleAdded, detail)
}

// recordAutoAllowed is the Registry's word that an auto-allow rule let a write through without a card
// (connector.Registry.SetAutoAllowed): the audit names the rule, never a tap on a card.
func (h *Manager) recordAutoAllowed(ctx context.Context, ruleID, connectorID, action string) {
	key := ruleID
	if list := h.userRules.snap.Load(); list != nil {
		if i := slices.IndexFunc(*list, func(u connector.UserRule) bool { return u.ID() == ruleID }); i >= 0 {
			key = chatRuleKey((*list)[i])
		}
	}
	h.audit(context.WithoutCancel(ctx), connectorID, auditConnectorAutoAllowed, "rule:"+key, map[string]any{
		"approval_rule_id": key, "action": action,
	})
}
