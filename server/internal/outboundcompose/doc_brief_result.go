package outboundcompose

import (
	"slices"
	"time"
)

// DocBriefMarker is the idempotency sentinel prepended above a Core-adopted
// Decision Brief. It is part of the stable document envelope contract.
const DocBriefMarker = "<!-- persona:decision-brief -->"

// DefaultDocBriefDeadline matches the document-brief provider's single-pass
// generation budget (30s); the adapter uses it for the document prepare timeout.
const DefaultDocBriefDeadline = 30 * time.Second

// Authoritative Core airlock length band for a candidate brief body.
const (
	MinDocBriefRunes = 300
	MaxDocBriefRunes = 1150
)

// DocBriefOutcome is the neutral, zero-PII digest of one document-brief
// adoption. It carries only closed enum values, 16-hex SHA-256 scope hashes,
// a sanitized model id, durations, rune counts and closed guard codes — never
// raw document text, URLs, or bare identifiers. The model call and the heavy
// telemetry sink live in the optional document-brief module; Core uses this
// digest for the HTTP contract and local classification only.
type DocBriefOutcome struct {
	mode             Mode
	operation        DocOperation
	kind             OutcomeKind
	fallbackReason   FallbackReason
	actionHash       string
	accountScopeHash string
	targetScopeHash  string
	modelID          string
	latencyMs        int64
	docRunes         int
	briefRunes       int
	inserted         bool
	guardCodes       []string
	recordedAt       string
}

func (o DocBriefOutcome) Mode() Mode                     { return o.mode }
func (o DocBriefOutcome) Operation() DocOperation        { return o.operation }
func (o DocBriefOutcome) Kind() OutcomeKind              { return o.kind }
func (o DocBriefOutcome) FallbackReason() FallbackReason { return o.fallbackReason }
func (o DocBriefOutcome) ActionHash() string             { return o.actionHash }
func (o DocBriefOutcome) AccountScopeHash() string       { return o.accountScopeHash }
func (o DocBriefOutcome) TargetScopeHash() string        { return o.targetScopeHash }
func (o DocBriefOutcome) ModelID() string                { return o.modelID }
func (o DocBriefOutcome) LatencyMs() int64               { return o.latencyMs }
func (o DocBriefOutcome) DocRunes() int                  { return o.docRunes }
func (o DocBriefOutcome) BriefRunes() int                { return o.briefRunes }
func (o DocBriefOutcome) Inserted() bool                 { return o.inserted }
func (o DocBriefOutcome) GuardCodes() []string           { return slices.Clone(o.guardCodes) }
func (o DocBriefOutcome) RecordedAt() string             { return o.recordedAt }

// DocBriefResult is the immutable output of the hook-only document-brief route:
// the FinalDoc is byte-for-byte the raw baseline unless the Core airlock
// validated and re-assembled a candidate, in which case Inserted is true.
type DocBriefResult struct {
	finalDoc  string
	briefText string
	inserted  bool
	outcome   DocBriefOutcome
	// hookCodes carries the legal, already-classified annotation/guard codes
	// returned by the outbound hook provider that produced this candidate. They
	// are advisory hint signals only and never enter Core's canonical outcome
	// guard codes. On a rejected/empty candidate this is nil so a discarded
	// candidate's annotations cannot leak onto the untouched baseline.
	hookCodes []string
}

func (r DocBriefResult) FinalDoc() string         { return r.finalDoc }
func (r DocBriefResult) BriefText() string        { return r.briefText }
func (r DocBriefResult) Inserted() bool           { return r.inserted }
func (r DocBriefResult) Outcome() DocBriefOutcome { return r.outcome }

// HookCodes returns a defensive copy of the provider annotation/guard codes.
func (r DocBriefResult) HookCodes() []string { return slices.Clone(r.hookCodes) }
