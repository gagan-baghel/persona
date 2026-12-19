package assistantwire

// RouteOutboundAdaptTone rewrites an outbound message draft across sender
// identities (bot <-> user) while strictly preserving factual invariants.
const RouteOutboundAdaptTone = "POST /api/v1/assistant/outbound/adapt-tone"

// Error codes returned by RouteOutboundAdaptTone.
const (
	CodeToneAdaptInvalidRequest  = "tone_adapt_invalid_request"
	CodeToneAdaptUnavailable     = "tone_adapt_unavailable"
	CodeToneAdaptInvariantFailed = "tone_adapt_invariant_failed"
)

// OutboundConversationID identifies a target conversation in its source connector
// (for example, a chat or feed identifier) when requesting optional per-conversation
// owner voice adaptation.
type OutboundConversationID string

// OutboundToneAdaptRequest is the wire payload for RouteOutboundAdaptTone.
// Owner identity details (such as owner_name) are strictly derived on the server.
// Source and ConversationID are optional additive fields; when both are provided
// on a bot -> user adaptation request, the server may inject pure human-typed
// owner style samples from that conversation after checking visibility guards.
type OutboundToneAdaptRequest struct {
	Text           string                 `json:"text"`
	FromIdentity   string                 `json:"from_identity"`
	ToIdentity     string                 `json:"to_identity"`
	Locale         string                 `json:"locale,omitempty"`
	Source         string                 `json:"source,omitempty"`
	ConversationID OutboundConversationID `json:"conversation_id,omitempty"`
}

// OutboundToneAdaptResponse carries the adapted message text for the owner to
// inspect and explicitly approve before sending.
type OutboundToneAdaptResponse struct {
	Text string `json:"text"`
}

func init() { Routes = append(Routes, RouteOutboundAdaptTone) }
