package connectorwire

import (
	"context"

	"github.com/nwverse/persona/sdk/go/wire"
)

// Outbound send payloads share the schema-generated SDK closed enums and wire
// value types so built-in connectors, connector/serve, and connector/proc stay
// strictly aligned with schema/extension/connector.schema.json.
type (
	OutboundIdentity  = wire.ConnectorOutboundIdentity
	OutboundChatScope = wire.ConnectorOutboundChatScope
	OutboundOutcome   = wire.ConnectorOutboundOutcome
	OutboundMention   = wire.ConnectorOutboundMention
	OutboundOption    = wire.ConnectorOutboundOption
)

const (
	OutboundIdentityBot  OutboundIdentity = wire.ConnectorOutboundIdentityBot
	OutboundIdentityUser OutboundIdentity = wire.ConnectorOutboundIdentityUser

	OutboundChatScopeGroup   OutboundChatScope = wire.ConnectorOutboundChatScopeGroup
	OutboundChatScopeOwnerDM OutboundChatScope = wire.ConnectorOutboundChatScopeOwnerDm
	OutboundChatScopeBotDM   OutboundChatScope = wire.ConnectorOutboundChatScopeBotDm
	OutboundChatScopeUnknown OutboundChatScope = wire.ConnectorOutboundChatScopeUnknown

	OutboundOutcomeSent             OutboundOutcome = wire.ConnectorOutboundOutcomeSent
	OutboundOutcomeAlreadyDelivered OutboundOutcome = wire.ConnectorOutboundOutcomeAlreadyDelivered
	OutboundOutcomeRefused          OutboundOutcome = wire.ConnectorOutboundOutcomeRefused
	OutboundOutcomeUnavailable      OutboundOutcome = wire.ConnectorOutboundOutcomeUnavailable
	OutboundOutcomeUnknown          OutboundOutcome = wire.ConnectorOutboundOutcomeUnknown
)

// OutboundPrepare asks a connector for read-only sender options before an
// outbound approval card or sender picker is shown. Implementations must never
// send a message or mutate remote state.
type OutboundPrepare struct {
	Channel       string            `json:"channel"`
	Target        string            `json:"target"`
	Text          string            `json:"text"`
	Mentions      []OutboundMention `json:"mentions,omitempty"`
	ReplyTo       string            `json:"reply_to,omitempty"`
	ReplyInThread bool              `json:"reply_in_thread,omitempty"`
	SourceAccount string            `json:"source_account,omitempty"`
}

// OutboundPrepareResult is PrepareOutbound's answer. Supported false tells the
// hub this connector does not handle the requested channel. CanonicalTarget is
// an optional shared conversation target resolved from a connector-private
// target alias so the hub can re-probe peer connectors in a second phase.
type OutboundPrepareResult struct {
	Supported       bool             `json:"supported"`
	Options         []OutboundOption `json:"options,omitempty"`
	CanonicalTarget string           `json:"canonical_target,omitempty"`
	ReplyPreview    string           `json:"reply_preview,omitempty"`
}

// OutboundSend delivers one owner-approved outbound message through the chosen
// sender option. RequestKey is stable across retries of the same approval.
type OutboundSend struct {
	RequestKey     string            `json:"request_key"`
	OptionKey      string            `json:"option_key"`
	Channel        string            `json:"channel"`
	Target         string            `json:"target"`
	ResolvedTarget string            `json:"resolved_target,omitempty"`
	Text           string            `json:"text"`
	Mentions       []OutboundMention `json:"mentions,omitempty"`
	ReplyTo        string            `json:"reply_to,omitempty"`
	ReplyInThread  bool              `json:"reply_in_thread,omitempty"`
}

// OutboundSendResult is SendOutbound's honest outcome. Only OutboundOutcomeSent
// and OutboundOutcomeAlreadyDelivered confirm delivery.
type OutboundSendResult struct {
	Outcome      OutboundOutcome   `json:"outcome"`
	MessageRef   string            `json:"message_ref,omitempty"`
	RecallAction string            `json:"recall_action,omitempty"`
	Target       map[string]string `json:"target,omitempty"`
	Reason       string            `json:"reason,omitempty"`
}

// OutboundSender is a connector declaring CapOutboundSend that can prepare
// sender choices for an outbound approval card and execute one approved send.
type OutboundSender interface {
	PrepareOutbound(ctx context.Context, req OutboundPrepare) (OutboundPrepareResult, error)
	SendOutbound(ctx context.Context, req OutboundSend) (OutboundSendResult, error)
}

// OutboundSenderOf returns c as an OutboundSender when its manifest declares
// CapOutboundSend. A proxy implements every interface and is considered an
// OutboundSender only when its manifest declares CapOutboundSend.
func OutboundSenderOf(c Connector) (OutboundSender, bool) {
	if c == nil || !c.Manifest().Has(CapOutboundSend) {
		return nil, false
	}
	s, ok := c.(OutboundSender)
	return s, ok
}

type preferredOutboundIdentityKey struct{}

// WithPreferredOutboundIdentity passes the owner's configured default outbound
// identity into an in-process PrepareOutbound call (for example, so built-in
// larkcli can decide whether to expose its user option when the owner explicitly
// set the default identity to user).
func WithPreferredOutboundIdentity(ctx context.Context, identity OutboundIdentity) context.Context {
	return context.WithValue(ctx, preferredOutboundIdentityKey{}, identity)
}

// PreferredOutboundIdentity reads the preferred outbound identity carried in ctx.
func PreferredOutboundIdentity(ctx context.Context) OutboundIdentity {
	id, _ := ctx.Value(preferredOutboundIdentityKey{}).(OutboundIdentity)
	return id
}
