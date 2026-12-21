package connectorwire

import (
	"strings"
)

const (
	outboundEventIDPrefix = "obe_"
	outboundEventIDLen    = len(outboundEventIDPrefix) + 32
)

// OutboundEventID is the opaque zero-PII correlation token shared across pre-send intent,
// settlement, and telemetry ("obe_" + 32 lowercase ASCII hex chars).
type OutboundEventID string

// String returns the outbound event ID as it is on the wire.
func (id OutboundEventID) String() string { return string(id) }

// Normalize returns the canonical lowercase OutboundEventID when valid, or "" otherwise.
func (id OutboundEventID) Normalize() OutboundEventID {
	trimmed := strings.TrimSpace(string(id))
	if len(trimmed) != outboundEventIDLen || !strings.HasPrefix(trimmed, outboundEventIDPrefix) {
		return ""
	}
	for i := len(outboundEventIDPrefix); i < len(trimmed); i++ {
		c := trimmed[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return ""
		}
	}
	return OutboundEventID(strings.ToLower(trimmed))
}

// Valid reports whether id is a well-formed outbound event ID.
func (id OutboundEventID) Valid() bool {
	return id.Normalize() != ""
}

// TargetKind classifies the conversation shape of a scoped outbound target and alias edge.
// Values outside TargetKinds are not Valid and fail closed.
type TargetKind string

const (
	TargetKindGroup   TargetKind = "group"
	TargetKindUserP2P TargetKind = "user_p2p"
	TargetKindBotP2P  TargetKind = "bot_p2p"
)

// TargetKinds lists every known TargetKind, in order.
var TargetKinds = []TargetKind{
	TargetKindGroup,
	TargetKindUserP2P,
	TargetKindBotP2P,
}

// String returns the target kind as it is stored and sent on the wire.
func (k TargetKind) String() string { return string(k) }

// Valid reports whether k is one of TargetKinds.
func (k TargetKind) Valid() bool {
	switch k {
	case TargetKindGroup, TargetKindUserP2P, TargetKindBotP2P:
		return true
	default:
		return false
	}
}

// TargetKindFromChatScope maps a connector's OutboundChatScope to a closed TargetKind,
// failing closed (ok=false) on OutboundChatScopeUnknown or unrecognized values.
func TargetKindFromChatScope(scope OutboundChatScope) (TargetKind, bool) {
	switch scope {
	case OutboundChatScopeGroup:
		return TargetKindGroup, true
	case OutboundChatScopeOwnerDM:
		return TargetKindUserP2P, true
	case OutboundChatScopeBotDM:
		return TargetKindBotP2P, true
	default:
		return "", false
	}
}

// SendFactOutcome is the closed lifecycle state of a durable outbound send fact in sent_as_user.
type SendFactOutcome string

const (
	SendFactOutcomePending          SendFactOutcome = "pending"
	SendFactOutcomeSent             SendFactOutcome = "sent"
	SendFactOutcomeAlreadyDelivered SendFactOutcome = "already_delivered"
	SendFactOutcomeOutcomeUnknown   SendFactOutcome = "outcome_unknown"
	SendFactOutcomeRefused          SendFactOutcome = "refused"
	SendFactOutcomeUnavailable      SendFactOutcome = "unavailable"
)

// SendFactOutcomes lists every known SendFactOutcome, in order.
var SendFactOutcomes = []SendFactOutcome{
	SendFactOutcomePending,
	SendFactOutcomeSent,
	SendFactOutcomeAlreadyDelivered,
	SendFactOutcomeOutcomeUnknown,
	SendFactOutcomeRefused,
	SendFactOutcomeUnavailable,
}

// String returns the send fact outcome as it is stored in let_through.outcome.
func (o SendFactOutcome) String() string { return string(o) }

// Valid reports whether o is one of SendFactOutcomes.
func (o SendFactOutcome) Valid() bool {
	switch o {
	case SendFactOutcomePending,
		SendFactOutcomeSent,
		SendFactOutcomeAlreadyDelivered,
		SendFactOutcomeOutcomeUnknown,
		SendFactOutcomeRefused,
		SendFactOutcomeUnavailable:
		return true
	default:
		return false
	}
}

// Delivered reports whether o represents confirmed external delivery.
func (o SendFactOutcome) Delivered() bool {
	return o == SendFactOutcomeSent || o == SendFactOutcomeAlreadyDelivered
}

// Terminal reports whether o is a valid non-pending final state.
func (o SendFactOutcome) Terminal() bool {
	return o.Valid() && o != SendFactOutcomePending
}

// AliasEvidenceSource identifies the trusted connector evidence that produced a target alias edge.
type AliasEvidenceSource string

const (
	AliasEvidencePrepareCanonical  AliasEvidenceSource = "prepare_canonical"
	AliasEvidencePrepareResolved   AliasEvidenceSource = "prepare_resolved"
	AliasEvidenceSendReceipt       AliasEvidenceSource = "send_receipt"
	AliasEvidenceConnectorAsserted AliasEvidenceSource = "connector_asserted"
)

// AliasEvidenceSources lists every known AliasEvidenceSource, in order.
var AliasEvidenceSources = []AliasEvidenceSource{
	AliasEvidencePrepareCanonical,
	AliasEvidencePrepareResolved,
	AliasEvidenceSendReceipt,
	AliasEvidenceConnectorAsserted,
}

// String returns the alias evidence source as it is stored.
func (s AliasEvidenceSource) String() string { return string(s) }

// Valid reports whether s is one of AliasEvidenceSources.
func (s AliasEvidenceSource) Valid() bool {
	switch s {
	case AliasEvidencePrepareCanonical,
		AliasEvidencePrepareResolved,
		AliasEvidenceSendReceipt,
		AliasEvidenceConnectorAsserted:
		return true
	default:
		return false
	}
}

// AliasStatus is the quarantine status of a durable outbound_target_aliases row.
type AliasStatus string

const (
	AliasStatusActive     AliasStatus = "active"
	AliasStatusConflicted AliasStatus = "conflicted"
)

// AliasStatuses lists every known AliasStatus, in order.
var AliasStatuses = []AliasStatus{
	AliasStatusActive,
	AliasStatusConflicted,
}

// String returns the alias status as it is stored.
func (s AliasStatus) String() string { return string(s) }

// Valid reports whether s is one of AliasStatuses.
func (s AliasStatus) Valid() bool {
	switch s {
	case AliasStatusActive, AliasStatusConflicted:
		return true
	default:
		return false
	}
}
