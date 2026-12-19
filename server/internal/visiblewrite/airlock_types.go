package visiblewrite

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/entityref"
)

// MentionRef represents an authorized recipient mention attached to an outbound payload.
type MentionRef struct {
	id          string
	displayName string
	rawToken    string
}

// NewMentionRef builds an immutable MentionRef.
func NewMentionRef(id, displayName, rawToken string) MentionRef {
	return MentionRef{
		id:          strings.TrimSpace(id),
		displayName: strings.TrimSpace(displayName),
		rawToken:    strings.TrimSpace(rawToken),
	}
}

func (m MentionRef) ID() string          { return m.id }
func (m MentionRef) DisplayName() string { return m.displayName }
func (m MentionRef) RawToken() string    { return m.rawToken }
func (m MentionRef) Valid() bool         { return m.id != "" || m.displayName != "" || m.rawToken != "" }

// AttachmentRef represents an immutable attachment descriptor bound into the payload hash.
type AttachmentRef struct {
	id       string
	name     string
	sha256   string
	mimeType string
	url      string
}

// NewAttachmentRef builds an immutable AttachmentRef.
func NewAttachmentRef(id, name, sha256Hex, mimeType, rawURL string) AttachmentRef {
	return AttachmentRef{
		id:       strings.TrimSpace(id),
		name:     strings.TrimSpace(name),
		sha256:   strings.ToLower(strings.TrimSpace(sha256Hex)),
		mimeType: strings.TrimSpace(mimeType),
		url:      strings.TrimSpace(rawURL),
	}
}

func (a AttachmentRef) ID() string       { return a.id }
func (a AttachmentRef) Name() string     { return a.name }
func (a AttachmentRef) SHA256() string   { return a.sha256 }
func (a AttachmentRef) MIMEType() string { return a.mimeType }
func (a AttachmentRef) URL() string      { return a.url }
func (a AttachmentRef) Valid() bool {
	return a.id != "" || a.name != "" || a.sha256 != "" || a.url != ""
}

// PayloadTarget identifies the canonical destination and sender parameters bound to an outbound payload.
type PayloadTarget struct {
	channel       Channel
	destination   string
	replyTo       string
	replyInThread bool
	subject       string
	sender        string
	accountScope  string
}

// PayloadTargetOption configures optional fields on a PayloadTarget.
type PayloadTargetOption func(*PayloadTarget)

func WithTargetReplyTo(replyTo string) PayloadTargetOption {
	return func(t *PayloadTarget) { t.replyTo = strings.TrimSpace(replyTo) }
}

func WithTargetReplyInThread(inThread bool) PayloadTargetOption {
	return func(t *PayloadTarget) { t.replyInThread = inThread }
}

func WithTargetSubject(subject string) PayloadTargetOption {
	return func(t *PayloadTarget) { t.subject = normalizeLF(strings.TrimSpace(subject)) }
}

func WithTargetSender(sender string) PayloadTargetOption {
	return func(t *PayloadTarget) { t.sender = strings.TrimSpace(sender) }
}

func WithTargetAccountScope(scope string) PayloadTargetOption {
	return func(t *PayloadTarget) { t.accountScope = strings.TrimSpace(scope) }
}

// NewPayloadTarget constructs an immutable PayloadTarget.
func NewPayloadTarget(channel Channel, destination string, opts ...PayloadTargetOption) PayloadTarget {
	t := PayloadTarget{
		channel:     channel,
		destination: strings.TrimSpace(destination),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&t)
		}
	}
	return t
}

func (t PayloadTarget) Channel() Channel     { return t.channel }
func (t PayloadTarget) Destination() string  { return t.destination }
func (t PayloadTarget) ReplyTo() string      { return t.replyTo }
func (t PayloadTarget) ReplyInThread() bool  { return t.replyInThread }
func (t PayloadTarget) Subject() string      { return t.subject }
func (t PayloadTarget) Sender() string       { return t.sender }
func (t PayloadTarget) AccountScope() string { return t.accountScope }

// Diagnostic is an anonymous structured finding produced by PrepareEnvelope or composed-output
// validation. Subject carries only local slot/field tags for caller inspection and is never
// serialized into anonymous TelemetrySummary logs.
type Diagnostic struct {
	code    DiagnosticCode
	subject string
	detail  string
}

// NewDiagnostic builds an immutable Diagnostic carrying a closed code and anonymous metadata.
func NewDiagnostic(code DiagnosticCode, subject, detail string) Diagnostic {
	return Diagnostic{
		code:    code,
		subject: strings.TrimSpace(subject),
		detail:  strings.TrimSpace(detail),
	}
}

func (d Diagnostic) Code() DiagnosticCode { return d.code }
func (d Diagnostic) Subject() string      { return d.subject }
func (d Diagnostic) Detail() string       { return d.detail }
func (d Diagnostic) Valid() bool          { return d.code.Valid() }

// --- Inert Optional Value Types (retained for schema compatibility; no PR 1/2 business logic) ---

// SourceRef is an inert optional provenance descriptor for a Fact.
type SourceRef struct {
	kind   string
	id     string
	label  string
	origin ProvenanceOrigin
}

func NewSourceRef(kind, id, label string, origin ProvenanceOrigin) SourceRef {
	return SourceRef{
		kind:   strings.TrimSpace(kind),
		id:     strings.TrimSpace(id),
		label:  strings.TrimSpace(label),
		origin: origin,
	}
}

func (s SourceRef) Kind() string             { return s.kind }
func (s SourceRef) ID() string               { return s.id }
func (s SourceRef) Label() string            { return s.label }
func (s SourceRef) Origin() ProvenanceOrigin { return s.origin }
func (s SourceRef) Valid() bool              { return s.kind != "" && s.origin.Valid() }

// Fact is an inert optional grounded fact container (no PR 1/2 filtering or enforcement).
type Fact struct {
	id         string
	source     SourceRef
	statement  string
	epistemic  EpistemicStatus
	disclosure DisclosureScope
}

func NewFact(id string, source SourceRef, statement string, epistemic EpistemicStatus, disclosure DisclosureScope) Fact {
	return Fact{
		id:         strings.TrimSpace(id),
		source:     source,
		statement:  normalizeLF(strings.TrimSpace(statement)),
		epistemic:  epistemic,
		disclosure: disclosure,
	}
}

func (f Fact) ID() string                  { return f.id }
func (f Fact) Source() SourceRef           { return f.source }
func (f Fact) Statement() string           { return f.statement }
func (f Fact) Epistemic() EpistemicStatus  { return f.epistemic }
func (f Fact) Disclosure() DisclosureScope { return f.disclosure }
func (f Fact) Valid() bool {
	return f.id != "" && f.source.Valid() && f.statement != "" && f.epistemic.Valid() && f.disclosure.Valid()
}

// DecisionAsk is an inert optional structured decision item on a CommunicationIntent.
type DecisionAsk struct {
	id    string
	text  string
	owner string
}

func NewDecisionAsk(id, text, owner string) DecisionAsk {
	return DecisionAsk{
		id:    strings.TrimSpace(id),
		text:  normalizeLF(strings.TrimSpace(text)),
		owner: strings.TrimSpace(owner),
	}
}

func (a DecisionAsk) ID() string    { return a.id }
func (a DecisionAsk) Text() string  { return a.text }
func (a DecisionAsk) Owner() string { return a.owner }
func (a DecisionAsk) Valid() bool   { return a.text != "" }

// CommunicationIntent is an optional lightweight metadata container for purpose/background.
type CommunicationIntent struct {
	purpose   IntentPurpose
	topic     string
	whyNow    string
	scope     string
	decisions []DecisionAsk
}

type IntentOption func(*CommunicationIntent)

func WithIntentTopic(topic string) IntentOption {
	return func(i *CommunicationIntent) { i.topic = strings.TrimSpace(topic) }
}

func WithIntentWhyNow(whyNow string) IntentOption {
	return func(i *CommunicationIntent) { i.whyNow = normalizeLF(strings.TrimSpace(whyNow)) }
}

func WithIntentScope(scope string) IntentOption {
	return func(i *CommunicationIntent) { i.scope = normalizeLF(strings.TrimSpace(scope)) }
}

func WithIntentDecisions(decisions []DecisionAsk) IntentOption {
	return func(i *CommunicationIntent) {
		if len(decisions) > 0 {
			i.decisions = slices.Clone(decisions)
		}
	}
}

func NewCommunicationIntent(purpose IntentPurpose, opts ...IntentOption) CommunicationIntent {
	ci := CommunicationIntent{purpose: purpose}
	for _, opt := range opts {
		if opt != nil {
			opt(&ci)
		}
	}
	return ci
}

func (c CommunicationIntent) Purpose() IntentPurpose   { return c.purpose }
func (c CommunicationIntent) Topic() string            { return c.topic }
func (c CommunicationIntent) WhyNow() string           { return c.whyNow }
func (c CommunicationIntent) Scope() string            { return c.scope }
func (c CommunicationIntent) Decisions() []DecisionAsk { return slices.Clone(c.decisions) }
func (c CommunicationIntent) Valid() bool              { return c.purpose.Valid() }

func (c CommunicationIntent) clone() *CommunicationIntent {
	cp := CommunicationIntent{
		purpose:   c.purpose,
		topic:     c.topic,
		whyNow:    c.whyNow,
		scope:     c.scope,
		decisions: slices.Clone(c.decisions),
	}
	return &cp
}

// --- Envelope ---

// Envelope is the immutable Phase 1 airlock preparation input describing a single outbound write.
// Audience is always derived from ToolPolicy and cannot be overridden independently.
type Envelope struct {
	actionID               string
	revision               uint64
	rendererVersion        string
	channel                Channel
	origin                 Origin
	scope                  PrivacyScope
	audienceRegister       AudienceRegister
	policy                 ToolPolicy
	target                 PayloadTarget
	draft                  string
	ask                    string
	contextRefs            []string
	allowedContextSnippets []string
	intent                 *CommunicationIntent
	facts                  []Fact
	refs                   []entityref.Ref
	mentions               []MentionRef
	links                  []string
	attachments            []AttachmentRef
	changes                []string
	handlePrefixes         []string
	autolinks              []string
	humanRefs              []string
	handoff                *entityref.HandoffPayload
}

// EnvelopeOption configures optional fields on an Envelope.
type EnvelopeOption func(*Envelope)

func WithActionID(id string) EnvelopeOption {
	return func(e *Envelope) { e.actionID = strings.TrimSpace(id) }
}

func WithRevision(rev uint64) EnvelopeOption {
	return func(e *Envelope) { e.revision = rev }
}

func WithRendererVersion(version string) EnvelopeOption {
	return func(e *Envelope) { e.rendererVersion = strings.TrimSpace(version) }
}

func WithChannel(ch Channel) EnvelopeOption {
	return func(e *Envelope) {
		if ch.Valid() {
			e.channel = ch
		}
	}
}

func WithOrigin(o Origin) EnvelopeOption {
	return func(e *Envelope) {
		if o.Valid() {
			e.origin = o
		}
	}
}

func WithPrivacyScope(scope PrivacyScope) EnvelopeOption {
	return func(e *Envelope) {
		if scope.Valid() {
			e.scope = scope
		}
	}
}

func WithAudienceRegister(reg AudienceRegister) EnvelopeOption {
	return func(e *Envelope) {
		if reg.Valid() {
			e.audienceRegister = reg
		}
	}
}

func WithTarget(target PayloadTarget) EnvelopeOption {
	return func(e *Envelope) { e.target = target }
}

// WithAsk attaches the 1-line ask stating what the recipient should know or do.
func WithAsk(ask string) EnvelopeOption {
	return func(e *Envelope) { e.ask = normalizeLF(strings.TrimSpace(ask)) }
}

// WithContextRefs attaches context reference identifiers (e.g. todo_id, thread_id, doc_id).
func WithContextRefs(refs []string) EnvelopeOption {
	return func(e *Envelope) {
		if len(refs) > 0 {
			e.contextRefs = cleanUniqueStrings(refs)
		}
	}
}

// WithAllowedContextSnippets supplies trusted context snippets whose ASCII runs may appear in
// composed output without triggering the ASCII subset guard.
func WithAllowedContextSnippets(snippets []string) EnvelopeOption {
	return func(e *Envelope) {
		if len(snippets) > 0 {
			e.allowedContextSnippets = slices.Clone(snippets)
		}
	}
}

func WithIntent(intent CommunicationIntent) EnvelopeOption {
	return func(e *Envelope) {
		if intent.Valid() {
			e.intent = intent.clone()
		}
	}
}

func WithFacts(facts []Fact) EnvelopeOption {
	return func(e *Envelope) {
		if len(facts) > 0 {
			e.facts = slices.Clone(facts)
		}
	}
}

func WithEnvelopeEntityRefs(refs []entityref.Ref) EnvelopeOption {
	return func(e *Envelope) {
		if len(refs) > 0 {
			e.refs = slices.Clone(refs)
		}
	}
}

func WithMentions(mentions []MentionRef) EnvelopeOption {
	return func(e *Envelope) {
		if len(mentions) > 0 {
			e.mentions = slices.Clone(mentions)
		}
	}
}

func WithLinks(links []string) EnvelopeOption {
	return func(e *Envelope) {
		if len(links) > 0 {
			e.links = cleanUniqueStrings(links)
		}
	}
}

func WithAttachments(attachments []AttachmentRef) EnvelopeOption {
	return func(e *Envelope) {
		if len(attachments) > 0 {
			e.attachments = slices.Clone(attachments)
		}
	}
}

func WithChanges(changes []string) EnvelopeOption {
	return func(e *Envelope) {
		if len(changes) > 0 {
			e.changes = slices.Clone(changes)
		}
	}
}

func WithEnvelopeHandlePrefixes(prefixes []string) EnvelopeOption {
	return func(e *Envelope) {
		if len(prefixes) > 0 {
			e.handlePrefixes = cleanUniqueStrings(prefixes)
		}
	}
}

func WithEnvelopeAutolinks(prefixes []string) EnvelopeOption {
	return func(e *Envelope) {
		if len(prefixes) > 0 {
			e.autolinks = cleanUniqueStrings(prefixes)
		}
	}
}

func WithEnvelopeHumanRefs(refs []string) EnvelopeOption {
	return func(e *Envelope) {
		if len(refs) > 0 {
			e.humanRefs = cleanUniqueStrings(refs)
		}
	}
}

func WithEnvelopeHandoff(payload entityref.HandoffPayload) EnvelopeOption {
	return func(e *Envelope) {
		if payload.Valid() {
			cp := payload
			e.handoff = &cp
		}
	}
}

// NewEnvelope builds an immutable Envelope with safe, fail-closed defaults for channel,
// rendererVersion, audienceRegister, and privacy scope when omitted. Audience is strictly bound
// to policy.Audience().
func NewEnvelope(policy ToolPolicy, draft string, opts ...EnvelopeOption) Envelope {
	e := Envelope{
		policy: policy.clone(),
		draft:  draft,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&e)
		}
	}
	if e.rendererVersion == "" {
		e.rendererVersion = RendererVersionV1
	}
	if !e.audienceRegister.Valid() {
		e.audienceRegister = RegisterEngineer
	}
	if !e.channel.Valid() {
		if e.target.Channel().Valid() {
			e.channel = e.target.Channel()
		} else {
			e.channel = inferChannelForTool(e.policy.ToolName())
		}
	}
	if !e.target.channel.Valid() {
		e.target.channel = e.channel
	}
	if !e.scope.Valid() {
		switch {
		case e.policy.Audience().IsHumanExternal():
			e.scope = PrivacyExternalShared
		case e.policy.Audience() == AudienceOwnerInternal:
			e.scope = PrivacyOwnerPrivate
		default:
			e.scope = PrivacyInternalWorkspace
		}
	}
	return e
}

func (e Envelope) ActionID() string                   { return e.actionID }
func (e Envelope) Revision() uint64                   { return e.revision }
func (e Envelope) RendererVersion() string            { return e.rendererVersion }
func (e Envelope) Channel() Channel                   { return e.channel }
func (e Envelope) Origin() Origin                     { return e.origin }
func (e Envelope) Scope() PrivacyScope                { return e.scope }
func (e Envelope) Audience() Audience                 { return e.policy.Audience() }
func (e Envelope) AudienceRegister() AudienceRegister { return e.audienceRegister }
func (e Envelope) Policy() ToolPolicy                 { return e.policy.clone() }
func (e Envelope) Target() PayloadTarget              { return e.target }
func (e Envelope) Draft() string                      { return e.draft }
func (e Envelope) Ask() string                        { return e.ask }
func (e Envelope) ContextRefs() []string              { return slices.Clone(e.contextRefs) }
func (e Envelope) AllowedContextSnippets() []string   { return slices.Clone(e.allowedContextSnippets) }
func (e Envelope) Facts() []Fact                      { return slices.Clone(e.facts) }
func (e Envelope) Refs() []entityref.Ref              { return slices.Clone(e.refs) }
func (e Envelope) Mentions() []MentionRef             { return slices.Clone(e.mentions) }
func (e Envelope) Links() []string                    { return slices.Clone(e.links) }
func (e Envelope) Attachments() []AttachmentRef       { return slices.Clone(e.attachments) }
func (e Envelope) Changes() []string                  { return slices.Clone(e.changes) }
func (e Envelope) HandlePrefixes() []string           { return slices.Clone(e.handlePrefixes) }
func (e Envelope) Autolinks() []string                { return slices.Clone(e.autolinks) }
func (e Envelope) HumanRefs() []string                { return slices.Clone(e.humanRefs) }

func (e Envelope) Intent() (CommunicationIntent, bool) {
	if e.intent == nil {
		return CommunicationIntent{}, false
	}
	return *e.intent.clone(), true
}

func (e Envelope) Handoff() (entityref.HandoffPayload, bool) {
	if e.handoff == nil {
		return entityref.HandoffPayload{}, false
	}
	return *e.handoff, true
}

func (e Envelope) withDraftBody(body string) Envelope {
	cp := e
	cp.draft = body
	return cp
}

func inferChannelForTool(toolName string) Channel {
	name := strings.ToLower(strings.TrimSpace(toolName))
	switch {
	case name == "mail_send" || strings.HasPrefix(name, "mail_"):
		return ChannelEmail
	case name == "github_comment" || name == "github_review" || strings.HasPrefix(name, "github_"):
		return ChannelCodeReview
	case name == "channel_reply":
		return ChannelChannelReply
	case name == "webpublishing_publish":
		return ChannelWebPublish
	case strings.HasPrefix(name, "larkcli:docs.") || strings.HasPrefix(name, "larkcli:sheets.") || strings.HasPrefix(name, "larkcli:bitable."):
		return ChannelDoc
	case name == "message_send" || name == "inbox_suggest" || name == "inbox_draft" ||
		name == "bot_group_reply" || name == "agent_communication" || name == "phone_messages_compose" ||
		strings.HasPrefix(name, "larkcli:im."):
		return ChannelIM
	default:
		return ChannelGeneric
	}
}

func normalizeLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}
