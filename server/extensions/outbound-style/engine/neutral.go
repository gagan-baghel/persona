package engine

// This file holds the small, domain-neutral vocabulary and pure text helpers the
// migrated style engine needs. In Core these closed sets and the slot/ASCII
// primitives live in the visiblewrite airlock package. The extension must not
// import Core, and the hub already ran the full airlock before calling
// outbound.prepare and re-runs it after the candidate returns, so the engine
// only keeps minimal structural helpers: placeholder protection, a compact
// ASCII-run extractor and control-character self-checks. These are quality
// gates, not the authoritative security boundary.

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// SlotOpenDelim and SlotCloseDelim frame placeholders (e.g. ⟦r1⟧) with Unicode
// mathematical white square brackets, exactly as Core's slot table does, so
// the tokens the hub sends stay recognizable.
const (
	SlotOpenDelim  = "\u27e6"
	SlotCloseDelim = "\u27e7"
)

// FormatSlotPlaceholder returns the canonical placeholder token for an id.
func FormatSlotPlaceholder(id string) string {
	return SlotOpenDelim + strings.TrimSpace(id) + SlotCloseDelim
}

// --- PrivacyScope (travel boundary; mirrors the neutral wire vocabulary) ---

const (
	privacyInvalid uint8 = iota
	privacyOwnerPrivate
	privacyInternalWorkspace
	privacyExternalShared
	privacyPublic
)

// PrivacyScope classifies how far an outbound message may travel.
type PrivacyScope struct{ value uint8 }

var (
	PrivacyOwnerPrivate      = PrivacyScope{value: privacyOwnerPrivate}
	PrivacyInternalWorkspace = PrivacyScope{value: privacyInternalWorkspace}
	PrivacyExternalShared    = PrivacyScope{value: privacyExternalShared}
	PrivacyPublic            = PrivacyScope{value: privacyPublic}
)

var privacyNames = [...]string{
	privacyOwnerPrivate:      "owner_private",
	privacyInternalWorkspace: "internal_workspace",
	privacyExternalShared:    "external_shared",
	privacyPublic:            "public",
}

func ParsePrivacyScope(raw string) (PrivacyScope, bool) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	for i := privacyOwnerPrivate; i <= privacyPublic; i++ {
		if privacyNames[i] == norm {
			return PrivacyScope{value: i}, true
		}
	}
	return PrivacyScope{}, false
}

func (s PrivacyScope) Valid() bool {
	return s.value >= privacyOwnerPrivate && s.value <= privacyPublic
}

func (s PrivacyScope) String() string {
	if !s.Valid() {
		return ""
	}
	return privacyNames[s.value]
}

// IsMoreRestrictiveThan reports whether s is strictly narrower than other.
func (s PrivacyScope) IsMoreRestrictiveThan(other PrivacyScope) bool {
	return s.Valid() && other.Valid() && s.value < other.value
}

// External reports whether the scope is visible outside the workspace.
func (s PrivacyScope) External() bool {
	return s.value == privacyExternalShared || s.value == privacyPublic
}

// --- AudienceRegister ---

const (
	registerInvalid uint8 = iota
	registerEngineer
	registerExecutive
)

// AudienceRegister is the reader register the prompt and symbol guard use.
type AudienceRegister struct{ value uint8 }

var (
	RegisterEngineer  = AudienceRegister{value: registerEngineer}
	RegisterExecutive = AudienceRegister{value: registerExecutive}
)

var registerNames = [...]string{
	registerEngineer:  "engineer",
	registerExecutive: "executive",
}

func ParseAudienceRegister(raw string) (AudienceRegister, bool) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	for i := registerEngineer; i <= registerExecutive; i++ {
		if registerNames[i] == norm {
			return AudienceRegister{value: i}, true
		}
	}
	return AudienceRegister{}, false
}

func (r AudienceRegister) Valid() bool {
	return r.value == registerEngineer || r.value == registerExecutive
}

func (r AudienceRegister) String() string {
	if !r.Valid() {
		return ""
	}
	return registerNames[r.value]
}

// --- IntentPurpose ---

const (
	purposeInvalid uint8 = iota
	purposeInform
	purposeAsk
	purposeReview
	purposeSignoff
)

// IntentPurpose is the closed neutral intent set the style engine understands.
type IntentPurpose struct{ value uint8 }

var (
	PurposeInform  = IntentPurpose{value: purposeInform}
	PurposeAsk     = IntentPurpose{value: purposeAsk}
	PurposeReview  = IntentPurpose{value: purposeReview}
	PurposeSignoff = IntentPurpose{value: purposeSignoff}
)

var purposeNames = [...]string{
	purposeInform:  "inform",
	purposeAsk:     "ask",
	purposeReview:  "review",
	purposeSignoff: "signoff",
}

func ParseIntentPurpose(raw string) (IntentPurpose, bool) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	for i := purposeInform; i <= purposeSignoff; i++ {
		if purposeNames[i] == norm {
			return IntentPurpose{value: i}, true
		}
	}
	return IntentPurpose{}, false
}

func (p IntentPurpose) Valid() bool {
	return p.value >= purposeInform && p.value <= purposeSignoff
}

func (p IntentPurpose) String() string {
	if !p.Valid() {
		return ""
	}
	return purposeNames[p.value]
}

// --- ProvenanceOrigin (snippet trust axis) ---

const (
	provenanceInvalid uint8 = iota
	provenanceHuman
	provenanceAgent
)

// ProvenanceOrigin marks whether a decoding snippet came from a human or an agent.
type ProvenanceOrigin struct{ value uint8 }

var (
	ProvenanceHuman = ProvenanceOrigin{value: provenanceHuman}
	ProvenanceAgent = ProvenanceOrigin{value: provenanceAgent}
)

var provenanceNames = [...]string{
	provenanceHuman: "human",
	provenanceAgent: "agent",
}

func (p ProvenanceOrigin) Valid() bool {
	return p.value == provenanceHuman || p.value == provenanceAgent
}

func (p ProvenanceOrigin) String() string {
	if !p.Valid() {
		return ""
	}
	return provenanceNames[p.value]
}

// --- Channel / Origin (open neutral vocabularies, telemetry only) ---

// Channel is the neutral transport category. The hub already maps vendors onto
// this neutral vocabulary; the extension treats it as an opaque label and keeps
// the raw string so an unknown channel still reaches anonymous telemetry.
type Channel struct{ value string }

// Neutral channel labels (mirror the wire vocabulary).
var (
	ChannelIM           = Channel{value: "im"}
	ChannelEmail        = Channel{value: "email"}
	ChannelDoc          = Channel{value: "doc"}
	ChannelCodeReview   = Channel{value: "code_review"}
	ChannelChannelReply = Channel{value: "channel_reply"}
	ChannelWebPublish   = Channel{value: "web_publish"}
	ChannelGeneric      = Channel{value: "generic"}
)

// ParseChannel wraps the raw wire channel label. The vocabulary is open, so an
// empty or unknown label is retained verbatim rather than rejected.
func ParseChannel(raw string) Channel { return Channel{value: strings.TrimSpace(raw)} }

func (c Channel) String() string { return c.value }
func (c Channel) Valid() bool    { return strings.TrimSpace(c.value) != "" }

// Origin is the Core entry point that produced the draft.
type Origin struct{ value string }

// Neutral origin labels.
var (
	OriginMain       = Origin{value: "main"}
	OriginLeader     = Origin{value: "leader"}
	OriginInboxAgent = Origin{value: "inbox_agent"}
	OriginDesktop    = Origin{value: "desktop"}
	OriginAPI        = Origin{value: "api"}
	OriginBotGroup   = Origin{value: "bot_group"}
	OriginNodeCLI    = Origin{value: "node_cli"}
)

// ParseOrigin wraps the raw wire origin label.
func ParseOrigin(raw string) Origin { return Origin{value: strings.TrimSpace(raw)} }

func (o Origin) String() string { return o.value }
func (o Origin) Valid() bool    { return strings.TrimSpace(o.value) != "" }

// --- Minimal diagnostics (anonymous guard codes only) ---

// DiagCode is a stable machine-readable guard code.
type DiagCode struct{ value string }

func (c DiagCode) String() string { return c.value }

var (
	DiagRawNativeTag          = DiagCode{value: "raw_native_tag"}
	DiagInvisibleControlChars = DiagCode{value: "invisible_control_chars"}
	DiagUnresolvedReference   = DiagCode{value: "unresolved_reference"}
	DiagUnauthorizedSlot      = DiagCode{value: "unauthorized_slot"}
)

// Diagnostic is one anonymous guard finding. It carries only a code and a
// structural target id, never outbound prose.
type Diagnostic struct {
	code   DiagCode
	target string
}

func NewDiagnostic(code DiagCode, target, _ string) Diagnostic {
	return Diagnostic{code: code, target: target}
}

func (d Diagnostic) Code() DiagCode { return d.code }
func (d Diagnostic) Valid() bool    { return d.code.value != "" }

// --- Minimal text helpers ---

// ExtractASCIIRuns returns distinct technical ASCII runs in first-occurrence
// order. It is intentionally compact: it strips placeholders, URLs and
// @mentions, then scans for identifier-like tokens that may contain the
// punctuation technical prose uses (::, <>, /, ., -, +, =). It is enough for
// cold-start term detection and the acknowledgement technical-symbol guard;
// the authoritative audience-aware ASCII coverage check remains in Core.
func ExtractASCIIRuns(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	cleaned := stripSlotPlaceholders(stripURLTokens(strings.ReplaceAll(text, "\r\n", "\n")))
	seen := make(map[string]struct{})
	var out []string
	record := func(tok string) {
		tok = strings.Trim(tok, ".,;:!?()[]{}<>\"'")
		if tok == "" {
			return
		}
		if _, dup := seen[tok]; dup {
			return
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			record(cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(cleaned); {
		c := cleaned[i]
		if c == '@' {
			flush()
			i++
			for i < len(cleaned) && (isASCIIAlnumByte(cleaned[i]) || cleaned[i] == '-' || cleaned[i] == '.') {
				i++
			}
			continue
		}
		if c >= utf8.RuneSelf {
			flush()
			_, size := utf8.DecodeRuneInString(cleaned[i:])
			i += size
			continue
		}
		if isTechnicalTokenByte(c) {
			cur.WriteByte(c)
			i++
			continue
		}
		// A punctuation run inside a token may join it to the next alnum.
		if cur.Len() > 0 && isTokenJoinByte(c) && i+1 < len(cleaned) && isASCIIAlnumByte(cleaned[i+1]) {
			cur.WriteByte(c)
			i++
			continue
		}
		flush()
		i++
	}
	flush()
	return out
}

func isTechnicalTokenByte(c byte) bool {
	return isASCIIAlnumByte(c) || c == '_' || c == '.' || c == ':' || c == '/' ||
		c == '-' || c == '+' || c == '=' || c == '<' || c == '>'
}

func isTokenJoinByte(c byte) bool {
	return c == '.' || c == ':' || c == '/' || c == '-' || c == '+' || c == '='
}

func isASCIIAlnumByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func stripSlotPlaceholders(s string) string {
	if !strings.Contains(s, SlotOpenDelim) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], SlotOpenDelim) {
			after := i + len(SlotOpenDelim)
			if close := strings.Index(s[after:], SlotCloseDelim); close > 0 && close <= 16 {
				b.WriteByte(' ')
				i = after + close + len(SlotCloseDelim)
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func stripURLTokens(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	for i := 0; i < n; {
		if (i == 0 || !isASCIILetterByte(s[i-1])) &&
			((n-i >= 8 && strings.EqualFold(s[i:i+8], "https://")) ||
				(n-i >= 7 && strings.EqualFold(s[i:i+7], "http://"))) {
			b.WriteByte(' ')
			for i < n {
				r, size := utf8.DecodeRuneInString(s[i:])
				if isURLTerminatorRune(r) {
					break
				}
				i += size
			}
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isASCIILetterByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// HasDisallowedInvisibleOrControl reports whether candidate introduces a
// disallowed Unicode Cf/control rune absent from draft. Newline and tab are
// allowed; other C0 controls and DEL are not.
func HasDisallowedInvisibleOrControl(draft, candidate string) bool {
	isBad := func(r rune) bool {
		if unicode.Is(unicode.Cf, r) {
			return true
		}
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return true
		}
		return false
	}
	allowed := make(map[rune]struct{})
	for _, r := range draft {
		if isBad(r) {
			allowed[r] = struct{}{}
		}
	}
	for _, r := range candidate {
		if isBad(r) {
			if _, ok := allowed[r]; !ok {
				return true
			}
		}
	}
	return false
}

// ContainsFencedCodeBlock reports a ``` or ~~~ fence line.
func ContainsFencedCodeBlock(s string) bool {
	for _, line := range strings.Split(normalizeLF(s), "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if len(trimmed) < 3 {
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			return true
		}
	}
	return false
}
