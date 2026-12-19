package engine

// This file defines the extension-local, domain-neutral message model that
// replaces Core's visiblewrite Envelope / PreparedWrite inside the migrated
// composer. The hub's airlock has already slotized and desensitized the draft
// before outbound.prepare and re-validates the candidate after return, so the
// extension does not reconstruct an Envelope: it carries only the fields the
// style loop actually needs and keeps placeholders intact.

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"
)

// SlotKind is the closed structural kind of one placeholder. The wire slot
// kind vocabulary is open, so unknown values collapse to SlotKindGeneric.
type SlotKind struct{ value string }

var (
	SlotKindGeneric = SlotKind{value: "generic"}
	SlotKindMention = SlotKind{value: "mention"}
	// SlotKindEntity's canonical wire value is entity_ref (schema
	// OutboundSlotKind); "entity"/"ref"/"reference" remain accepted aliases.
	SlotKindEntity = SlotKind{value: "entity_ref"}
	SlotKindLink   = SlotKind{value: "link"}
)

// ParseSlotKind maps the wire slot kind string to the engine's closed set.
func ParseSlotKind(raw string) SlotKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "mention", "user", "person", "at":
		return SlotKindMention
	case "entity_ref", "entity", "ref", "reference":
		return SlotKindEntity
	case "link", "url", "href":
		return SlotKindLink
	default:
		return SlotKindGeneric
	}
}

func (k SlotKind) String() string { return k.value }
func (k SlotKind) Valid() bool    { return k.value != "" }

// Slot is one structural placeholder already minted by the hub. It carries no
// raw sensitive value: only its stable id, kind and a non-sensitive label.
type Slot struct {
	id    string
	kind  SlotKind
	label string
}

// NewSlot builds a slot from its structural metadata.
func NewSlot(id string, kind SlotKind, label string) Slot {
	return Slot{id: strings.TrimSpace(id), kind: kind, label: strings.TrimSpace(label)}
}

func (s Slot) ID() string     { return s.id }
func (s Slot) Kind() SlotKind { return s.kind }
func (s Slot) Label() string  { return s.label }

// Placeholder returns the canonical token embedded in Text.
func (s Slot) Placeholder() string { return FormatSlotPlaceholder(s.id) }

// PresentIn reports whether the slot's canonical placeholder actually occurs
// in text. Wire slot metadata can describe a reference the editable draft
// renders as a bare label (for example "@Name") rather than the minted token.
// Such metadata must not be advertised as an output-authorized placeholder.
func (s Slot) PresentIn(text string) bool {
	return strings.Contains(text, s.Placeholder())
}

// Message is the neutral, slotized outbound request the engine rewrites. Its
// fields are construction-only; the engine reads them inside the package and
// the wire adapter builds it through NewMessage and the With* options.
type Message struct {
	text string
	ask  string

	purpose  IntentPurpose
	channel  Channel
	origin   Origin
	scope    PrivacyScope
	register AudienceRegister

	recipientCount int
	isGroup        bool

	slots []Slot

	// actionID/revision/accountScope optionally scope deduplication. The wire
	// contract does not carry an action id, so these stay empty in the
	// extension path and deduplication is disabled (single-shot per call).
	actionID     string
	revision     uint64
	accountScope string

	// verbatim/userEdited are per-call options, not wire fields.
	verbatim   bool
	userEdited bool
}

// MessageOption configures a Message at construction.
type MessageOption func(*Message)

// NewMessage builds the neutral request for a draft.
func NewMessage(text string, opts ...MessageOption) Message {
	m := Message{text: text}
	for _, opt := range opts {
		if opt != nil {
			opt(&m)
		}
	}
	return m
}

func WithMessageAsk(ask string) MessageOption {
	return func(m *Message) { m.ask = ask }
}
func WithMessagePurpose(p IntentPurpose) MessageOption {
	return func(m *Message) { m.purpose = p }
}
func WithMessageChannel(c Channel) MessageOption {
	return func(m *Message) { m.channel = c }
}
func WithMessageOrigin(o Origin) MessageOption {
	return func(m *Message) { m.origin = o }
}
func WithMessageScope(s PrivacyScope) MessageOption {
	return func(m *Message) { m.scope = s }
}
func WithMessageRegister(r AudienceRegister) MessageOption {
	return func(m *Message) { m.register = r }
}
func WithMessageRecipientCount(n int) MessageOption {
	return func(m *Message) { m.recipientCount = n }
}
func WithMessageIsGroup(group bool) MessageOption {
	return func(m *Message) { m.isGroup = group }
}
func WithMessageSlots(slots []Slot) MessageOption {
	return func(m *Message) { m.slots = slots }
}
func WithMessageActionID(id string) MessageOption {
	return func(m *Message) { m.actionID = id }
}
func WithMessageRevision(rev uint64) MessageOption {
	return func(m *Message) { m.revision = rev }
}
func WithMessageAccountScope(s string) MessageOption {
	return func(m *Message) { m.accountScope = s }
}
func WithMessageVerbatim(v bool) MessageOption {
	return func(m *Message) { m.verbatim = v }
}
func WithMessageUserEdited(v bool) MessageOption {
	return func(m *Message) { m.userEdited = v }
}

// Accessors expose the construction values to the wire adapter and tests.
func (m Message) Text() string               { return m.text }
func (m Message) Ask() string                { return m.ask }
func (m Message) Purpose() IntentPurpose     { return m.purpose }
func (m Message) Channel() Channel           { return m.channel }
func (m Message) Origin() Origin             { return m.origin }
func (m Message) Scope() PrivacyScope        { return m.scope }
func (m Message) Register() AudienceRegister { return m.register }
func (m Message) RecipientCount() int        { return m.recipientCount }
func (m Message) IsGroup() bool              { return m.isGroup }
func (m Message) Slots() []Slot              { return append([]Slot(nil), m.slots...) }
func (m Message) ActionID() string           { return m.actionID }
func (m Message) Revision() uint64           { return m.revision }
func (m Message) AccountScope() string       { return m.accountScope }
func (m Message) Verbatim() bool             { return m.verbatim }
func (m Message) UserEdited() bool           { return m.userEdited }

// ReviewView projects the message into the Group Review heuristic input.
func (m Message) ReviewView(draft string) ReviewMessage {
	return NewReviewMessage(m.purpose, m.ask, draft)
}

// ExternalHuman reports whether the message is addressed to an external human
// reader. Core's CheckEligibility gates the model rewrite on the audience being
// human-external; the extension derives that from the travel scope because the
// wire carries no separate audience-kind axis. Internal and owner-private
// drafts stay on the deterministic baseline.
func (m Message) ExternalHuman() bool {
	return m.scope.External()
}

// PreparedMessage is the deterministic, zero-model view of a Message. In Core
// this is visiblewrite.PreparedWrite; here the placeholder-preserving
// normalized draft is both the prompt input and the fail-open baseline because
// the extension never expands slots (the hub does that authoritatively).
type PreparedMessage struct {
	normalizedDraft  string
	baselineBody     string
	draftPayloadHash string
	slots            []Slot
}

// PrepareMessage normalizes the draft and freezes the structural slot list.
// Normalization collapses horizontal whitespace exactly like the extension's
// deterministic style baseline while preserving newlines and placeholders.
func PrepareMessage(m Message) PreparedMessage {
	normalized := NormalizeWhitespace(m.text)
	slots := make([]Slot, 0, len(m.slots))
	for _, s := range m.slots {
		id := strings.TrimSpace(s.id)
		if id == "" {
			continue
		}
		kind := s.kind
		if !kind.Valid() {
			kind = ParseSlotKind("")
		}
		slots = append(slots, NewSlot(id, kind, s.label))
	}
	sum := sha256.Sum256([]byte(normalized))
	return PreparedMessage{
		normalizedDraft:  normalized,
		baselineBody:     normalized,
		draftPayloadHash: hex.EncodeToString(sum[:]),
		slots:            slots,
	}
}

func (p PreparedMessage) NormalizedDraft() string  { return p.normalizedDraft }
func (p PreparedMessage) BaselineBody() string     { return p.baselineBody }
func (p PreparedMessage) DraftPayloadHash() string { return p.draftPayloadHash }
func (p PreparedMessage) Slots() []Slot            { return append([]Slot(nil), p.slots...) }

// NormalizeWhitespace trims the message and collapses runs of spaces/tabs into
// a single space while preserving line breaks and other layout whitespace.
func NormalizeWhitespace(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	prevSpace := false
	for _, r := range text {
		if r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteRune(' ')
			}
			prevSpace = true
			continue
		}
		if r == '\n' || r == '\r' {
			b.WriteRune(r)
			prevSpace = false
			continue
		}
		if r >= utf8.RuneSelf && isUnicodeSpace(r) {
			b.WriteRune(r)
			prevSpace = false
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

func isUnicodeSpace(r rune) bool {
	switch r {
	case '\u00A0', '\u2000', '\u2001', '\u2002', '\u2003', '\u2004', '\u2005',
		'\u2006', '\u2007', '\u2008', '\u2009', '\u200A', '\u202F', '\u205F', '\u3000':
		return true
	}
	return false
}

// ExceedsLengthBudget mirrors Core's deterministic inflation guard: the
// candidate may grow to roughly 1.5x the draft (integer ceil of
// (draft*3+1)/2), plus a cold-start / group-review allowance of 80 runes.
func ExceedsLengthBudget(draft, output string, coldStart bool) bool {
	draftRunes := utf8.RuneCountInString(strings.TrimSpace(normalizeLF(draft)))
	outRunes := utf8.RuneCountInString(strings.TrimSpace(normalizeLF(output)))
	limit := (draftRunes*3 + 1) / 2
	if coldStart {
		limit += 80
	}
	return outRunes > limit
}
