// Package outboundhookwire defines the domain-neutral contract through which
// Core asks independent providers to prepare outbound text and to observe
// delivery.
//
// The contract is deliberately small and carries no channel, vendor or
// product-specific vocabulary: Core callers map their own surface concepts onto
// the neutral enums here, and providers never see a Core-specific name. It holds
// only DTOs, enumerations, the Provider interface and trivial pure helpers; the
// bounded, fail-open dispatcher that fans calls out lives in
// internal/outboundhook (application layer).
//
// Invariants of the contract:
//
//   - Prepare returns candidates only. The caller decides whether a candidate
//     is adopted through the existing visible-write validation; neither this
//     package nor a provider writes, sends or mutates anything.
//   - Observe is best effort and carries only non-sensitive metadata.
//
// This package imports only the standard library so both Core and extensions can
// depend on it. It is listed in archguard/testdata/contracts.txt.
//
// # Design note on exported fields
//
// The contract deliberately exposes exported record fields (the strongly typed
// request and result DTOs below). The domain ratchets count exported-field
// records and named primitives only for application/library/seam packages,
// where a new package starts at a zero baseline that cannot be raised. The
// contract layer is the repository's designated home for these wire-facing
// records.
//
//persona:layer contract
package outboundhookwire

import (
	"context"
	"time"
)

// Surface selects the kind of outbound content a prepare call describes.
//
// It is a neutral wire vocabulary: Core callers map their own surface concepts
// onto these two values; providers never see a Core-specific name.
type Surface string

const (
	// SurfaceMessage is conversational or addressed text.
	SurfaceMessage Surface = "message"
	// SurfaceDocument is a document body or document edit.
	SurfaceDocument Surface = "document"
)

// Purpose is the neutral intent of the outbound content. The set is open:
// providers may treat unknown values as informational rather than rejecting
// them. Core-specific review workflows are mapped onto these neutral intents at
// the caller; this package deliberately does not name any one workflow.
type Purpose string

const (
	PurposeInform  Purpose = "inform"
	PurposeAsk     Purpose = "ask"
	PurposeReview  Purpose = "review"
	PurposeSignoff Purpose = "signoff"
)

// Channel is the neutral delivery channel vocabulary. It names the transport
// category, not a vendor or a specific integration.
type Channel string

const (
	ChannelIM         Channel = "im"
	ChannelEmail      Channel = "email"
	ChannelDocument   Channel = "doc"
	ChannelCodeReview Channel = "code_review"
	ChannelReply      Channel = "channel_reply"
	ChannelWebPublish Channel = "web_publish"
	ChannelGeneric    Channel = "generic"
)

// Origin identifies the Core entry point that produced the content.
type Origin string

const (
	OriginMain       Origin = "main"
	OriginLeader     Origin = "leader"
	OriginInboxAgent Origin = "inbox_agent"
	OriginDesktop    Origin = "desktop"
	OriginAPI        Origin = "api"
	OriginBotGroup   Origin = "bot_group"
	OriginNodeCLI    Origin = "node_cli"
)

// Audience is the intended reader register.
type Audience string

const (
	AudienceEngineer  Audience = "engineer"
	AudienceExecutive Audience = "executive"
)

// PrivacyScope describes how far the content is permitted to travel.
type PrivacyScope string

const (
	PrivacyOwnerPrivate      PrivacyScope = "owner_private"
	PrivacyInternalWorkspace PrivacyScope = "internal_workspace"
	PrivacyExternalShared    PrivacyScope = "external_shared"
	PrivacyPublic            PrivacyScope = "public"
)

// SlotID identifies one placeholder slot within a PrepareRequest.
//
// It is a named type rather than a bare string so contract-bare-id keeps the
// identifier strongly typed on the wire.
type SlotID string

// SlotKind classifies a slot. The values are neutral structural categories.
type SlotKind string

const (
	SlotKindEntityRef SlotKind = "entity_ref"
	SlotKindMention   SlotKind = "mention"
	SlotKindLink      SlotKind = "link"
)

// SlotMeta is metadata about one placeholder slot in Text.
//
// It carries only non-sensitive metadata: the slot identity, its structural
// kind and a short display label. It must never carry the raw referenced
// value, mention target, URL or other sensitive payload; those stay in Core's
// slot table and are resolved by the caller after adoption.
type SlotMeta struct {
	ID    SlotID
	Kind  SlotKind
	Label string
}

// Severity grades an Annotation.
type Severity string

const (
	// SeveritySoft is advisory: the send may proceed without a change.
	SeveritySoft Severity = "soft"
	// SeverityInfo is contextual information, not a blocker.
	SeverityInfo Severity = "info"
)

// Annotation is a provider-produced note about the content. Annotations are
// candidate feedback only; the caller decides what to surface and whether it
// blocks adoption through the visible-write airlock.
type Annotation struct {
	Code     string
	Severity Severity
	Message  string
}

// AnnotationHint is a domain-neutral advisory card category Core's presentation
// knows how to render. A provider's proprietary annotation Code is bound to one
// of these by composition-root wiring for the optional module that owns the
// code; the Core adapter itself never names a provider code namespace. The
// values are internal presentation categories, not wire protocol identifiers:
// the provider Code stays free-form and unchanged on the wire.
type AnnotationHint string

const (
	// AnnotationHintMissingDecisionAsk: the message may be missing the decision
	// or confirmation its recipients need.
	AnnotationHintMissingDecisionAsk AnnotationHint = "missing_decision_ask"
	// AnnotationHintDialectResidual: flagged internal shorthand may still
	// appear in the rewritten text.
	AnnotationHintDialectResidual AnnotationHint = "dialect_residual"
	// AnnotationHintReferencedDocStale: a document referenced from the draft
	// may be stale. It is a neutral document-domain category; the provider's
	// proprietary code (for example the proposal-brief extension's
	// brief.referenced_doc_stale) is bound to it by the composition root.
	AnnotationHintReferencedDocStale AnnotationHint = "referenced_doc_stale"
)

// PrepareRequest is the neutral input to a provider's prepare step.
//
// The text and optional ask are model-facing content. The dispatcher never logs
// them. Slots describe structure only and never contain raw sensitive values.
type PrepareRequest struct {
	Surface        Surface
	Purpose        Purpose
	Channel        Channel
	Origin         Origin
	Audience       Audience
	PrivacyScope   PrivacyScope
	Text           string
	Ask            string
	Lang           string
	RecipientCount int
	IsGroup        bool
	Slots          []SlotMeta
	AnnotationsIn  []Annotation
}

// ProviderID identifies a provider. It is a named type so the contract keeps
// provider identity distinct from arbitrary strings.
type ProviderID string

// PrepareResult is a provider's candidate output.
//
// Text is an optional candidate rewrite. An empty Text means the provider has
// no rewrite to propose and the caller keeps the original text unchanged.
// Annotations and GuardCodes are candidate signals; Model records the model
// that produced the result when the provider uses one. ProviderID names the
// producing provider and is backfilled by the dispatcher when empty.
type PrepareResult struct {
	Text        string
	Annotations []Annotation
	GuardCodes  []string
	Model       string
	ProviderID  ProviderID
}

// ObserveKind classifies an observed outbound event.
type ObserveKind string

const (
	// ObserveSent records a message that was sent.
	ObserveSent ObserveKind = "sent"
	// ObserveDocWrite records a document write.
	ObserveDocWrite ObserveKind = "doc_write"
)

// ObserveEvent is a best-effort delivery observation sent to providers.
//
// AccountHash is a non-reversible account identifier and DocRef is an opaque
// document reference; neither carries raw credentials or full account data.
type ObserveEvent struct {
	Surface     Surface
	Kind        ObserveKind
	Channel     Channel
	AccountHash string
	DocRef      string
	Timestamp   time.Time
}

// Provider is implemented by every outbound hook provider.
//
// Implementations must be safe for concurrent use because the dispatcher may
// call them from its bounded workers. Prepare returns candidates and must not
// send or mutate anything; Observe is best effort. The dispatcher isolates
// every call with its own timeout and panic recovery, so a provider never needs
// to defend the process against its own panics, though it should still respect
// the supplied context.
type Provider interface {
	// ID returns the stable, unique provider identifier used in logs and
	// result attribution. The dispatcher calls it exactly once, at
	// registration, and caches the result; it is never re-entered on a
	// timeout or failure path.
	ID() string
	// Prepare produces a candidate result for the request. It must respect ctx.
	Prepare(ctx context.Context, req PrepareRequest) (PrepareResult, error)
	// Observe records a delivery event. It must respect ctx.
	Observe(ctx context.Context, ev ObserveEvent) error
}

// ContributorID identifies one installed extension in the neutral discovery
// shape. It is a named type rather than a bare string so contract-bare-id
// keeps the identifier strongly typed on the wire.
type ContributorID string

// Contributor describes one installed extension that declares an outbound
// contribution, independent of whether its process is currently live. It is the
// generic discovery shape Core uses to map a neutral outbound domain to the
// extension that owns it when no composition-root registration exists (for
// example a trimmed/core-only build with the same extension installed from the
// marketplace). Surfaces are the manifest-declared domains the extension
// handles.
type Contributor struct {
	ID ContributorID
	// StorageKey is the extension's stable storage identity, which never changes
	// across an identity-preserving public-id rename. Model configuration and
	// model.complete purposes are keyed by this identity (see
	// assistantwire.ModelExtension.StorageKey); ID is the current public id used
	// for the runtime switch and display. Empty means the record has no distinct
	// storage key and callers fall back to ID.
	StorageKey ContributorID
	Surfaces   []Surface
}
