package connectorwire

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The ledger of what was written as the user (docs/extensions/connectors.md "Sent as the user"), as the manager's
// store keeps it (internal/db, migrations/0420_sent_as_user.sql, 20261209154643_sent_as_user_voice_gate.sql and
// 20261210045601_sent_as_user_authored.sql).

// SentVoicePipelineVersion tags rows produced under the deterministic outbound voice gate.
const SentVoicePipelineVersion = "e4.1"

// SentOriginKind classifies which Persona entry point originated an audited outbound write.
// A value this side does not know keeps its raw string on JSON round-trip and is not Valid.
type SentOriginKind string

const (
	SentOriginMain       SentOriginKind = "main"
	SentOriginLeader     SentOriginKind = "leader"
	SentOriginInboxAgent SentOriginKind = "inbox_agent"
	SentOriginDesktop    SentOriginKind = "desktop"
	SentOriginAPI        SentOriginKind = "api"
)

// SentOriginKinds lists every known SentOriginKind, in order.
var SentOriginKinds = []SentOriginKind{
	SentOriginMain,
	SentOriginLeader,
	SentOriginInboxAgent,
	SentOriginDesktop,
	SentOriginAPI,
}

// String returns the origin kind as it is on the wire.
func (k SentOriginKind) String() string { return string(k) }

// Valid reports whether k is one of SentOriginKinds.
func (k SentOriginKind) Valid() bool {
	switch k {
	case SentOriginMain, SentOriginLeader, SentOriginInboxAgent, SentOriginDesktop, SentOriginAPI:
		return true
	default:
		return false
	}
}

// VoiceTier classifies the relationship/communication tier ("A".."F") applied to an outbound write.
// A value this side does not know keeps its raw string on JSON round-trip and is not Valid.
type VoiceTier string

const (
	VoiceTierA VoiceTier = "A"
	VoiceTierB VoiceTier = "B"
	VoiceTierC VoiceTier = "C"
	VoiceTierD VoiceTier = "D"
	VoiceTierE VoiceTier = "E"
	VoiceTierF VoiceTier = "F"
)

// VoiceTiers lists every known VoiceTier, in order.
var VoiceTiers = []VoiceTier{
	VoiceTierA,
	VoiceTierB,
	VoiceTierC,
	VoiceTierD,
	VoiceTierE,
	VoiceTierF,
}

// String returns the voice tier as it is on the wire.
func (t VoiceTier) String() string { return string(t) }

// Valid reports whether t is one of VoiceTiers.
func (t VoiceTier) Valid() bool {
	switch t {
	case VoiceTierA, VoiceTierB, VoiceTierC, VoiceTierD, VoiceTierE, VoiceTierF:
		return true
	default:
		return false
	}
}

// SentAsUser is one write that went out through a connector's gate.
type SentAsUser struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Connector string    `json:"connector"`
	Action    string    `json:"action"`
	// Target is where it went, by connector; Origin the conversation that asked; LetThrough how the gate let it
	// through (all JSON objects).
	Target          json.RawMessage           `json:"target"`
	Text            string                    `json:"text"`
	Summary         string                    `json:"summary"`
	Origin          json.RawMessage           `json:"origin"`
	LetThrough      json.RawMessage           `json:"let_through"`
	MessageRef      string                    `json:"message_ref,omitempty"`
	RecalledAt      *time.Time                `json:"recalled_at,omitempty"`
	OriginKind      SentOriginKind            `json:"origin_kind,omitempty"`
	NodeID          wireids.MachineID         `json:"node_id,omitempty"`
	Lang            proto.VoiceLintLang       `json:"lang,omitempty"`
	VoiceTier       VoiceTier                 `json:"voice_tier,omitempty"`
	PipelineVersion string                    `json:"pipeline_version,omitempty"`
	LintHits        *proto.VoiceLintReport    `json:"lint_hits,omitempty"`
	EditReason      proto.VoiceLintEditReason `json:"edit_reason,omitempty"`
	// Authored is who wrote the text, ToneCard the tone card the composing path used and ToneCardVersion that card's
	// version (#28305); all empty on a row written before they existed, ToneCard also when no card was used, and
	// ToneCardVersion also when the version was not known.
	Authored        proto.SentAuthored    `json:"authored,omitempty"`
	ToneCard        proto.ToneCardID      `json:"tone_card,omitempty"`
	ToneCardVersion proto.ToneCardVersion `json:"tone_card_version,omitempty"`
	// SettledSeq is allocated strictly monotonically from sent_as_user_id_seq when a row settles out of
	// pending (or equal to ID for post-send inserts), leaving legacy N-1 rows at 0 (COALESCE(settled_seq, id)).
	SettledSeq      int64           `json:"settled_seq,omitempty"`
	OutboundEventID OutboundEventID `json:"outbound_event_id,omitempty"`
}

// NodeSentContext carries manager-attested provenance and voice-gate metadata from the assistant
// node-RPC handler into extmgr.RecordNodeSent without trusting node-supplied values.
type NodeSentContext struct {
	OriginKind    SentOriginKind
	LintHits      *proto.VoiceLintReport
	EditReason    proto.VoiceLintEditReason
	HasCardRecord bool
	SkipVoiceLint bool
}

type nodeSentContextKey struct{}

// WithNodeSentContext attaches manager-attested node-sent provenance to ctx.
func WithNodeSentContext(ctx context.Context, meta NodeSentContext) context.Context {
	return context.WithValue(ctx, nodeSentContextKey{}, meta)
}

// NodeSentContextFrom retrieves manager-attested node-sent provenance from ctx.
func NodeSentContextFrom(ctx context.Context) (NodeSentContext, bool) {
	if ctx == nil {
		return NodeSentContext{}, false
	}
	meta, ok := ctx.Value(nodeSentContextKey{}).(NodeSentContext)
	return meta, ok
}
