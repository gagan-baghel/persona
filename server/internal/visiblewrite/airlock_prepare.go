package visiblewrite

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/entityref"
	"github.com/nwverse/persona/server/internal/proto"
)

// TelemetrySummary is a strictly anonymous, zero-PII digest of an outbound airlock preparation and
// delivery verification pass. It carries only validated 64-char SHA-256 hex hashes, integer counts,
// and closed diagnostic/observation codes — never raw prose, raw IDs, URLs, or person names.
type TelemetrySummary struct {
	draftHash          string
	displayedHash      string
	sentHash           string
	unresolvedEntities int
	internalKeyLeaks   int
	diagnosticCounts   map[string]int
	observationCounts  map[string]int
	hashMatch          bool
}

func (t TelemetrySummary) DraftHash() string       { return t.draftHash }
func (t TelemetrySummary) DisplayedHash() string   { return t.displayedHash }
func (t TelemetrySummary) SentHash() string        { return t.sentHash }
func (t TelemetrySummary) UnresolvedEntities() int { return t.unresolvedEntities }
func (t TelemetrySummary) InternalKeyLeaks() int   { return t.internalKeyLeaks }
func (t TelemetrySummary) HashMatch() bool         { return t.hashMatch }

func (t TelemetrySummary) DiagnosticCounts() map[string]int {
	return maps.Clone(t.diagnosticCounts)
}

func (t TelemetrySummary) ObservationCounts() map[string]int {
	return maps.Clone(t.observationCounts)
}

func (t TelemetrySummary) ShortDraftHash() string     { return shortHex12(t.draftHash) }
func (t TelemetrySummary) ShortDisplayedHash() string { return shortHex12(t.displayedHash) }
func (t TelemetrySummary) ShortSentHash() string      { return shortHex12(t.sentHash) }

// FormatLogFields formats strictly anonymous key=value fields suitable for structured logs.
func (t TelemetrySummary) FormatLogFields() string {
	var parts []string
	if h := t.ShortDraftHash(); h != "" {
		parts = append(parts, "draft_hash="+h)
	}
	if h := t.ShortDisplayedHash(); h != "" && h != t.ShortDraftHash() {
		parts = append(parts, "displayed_hash="+h)
	}
	if h := t.ShortSentHash(); h != "" {
		parts = append(parts, "sent_hash="+h)
		parts = append(parts, fmt.Sprintf("hash_match=%t", t.hashMatch))
	}
	if t.unresolvedEntities > 0 {
		parts = append(parts, fmt.Sprintf("unresolved_entities=%d", t.unresolvedEntities))
	}
	if t.internalKeyLeaks > 0 {
		parts = append(parts, fmt.Sprintf("internal_key_leaks=%d", t.internalKeyLeaks))
	}
	if len(t.diagnosticCounts) > 0 {
		keys := slices.Sorted(maps.Keys(t.diagnosticCounts))
		items := make([]string, 0, len(keys))
		for _, k := range keys {
			items = append(items, fmt.Sprintf("%s:%d", k, t.diagnosticCounts[k]))
		}
		parts = append(parts, "diagnostics="+strings.Join(items, ","))
	}
	if len(t.observationCounts) > 0 {
		keys := slices.Sorted(maps.Keys(t.observationCounts))
		items := make([]string, 0, len(keys))
		for _, k := range keys {
			items = append(items, fmt.Sprintf("%s:%d", k, t.observationCounts[k]))
		}
		parts = append(parts, "observations="+strings.Join(items, ","))
	}
	return strings.Join(parts, " ")
}

type telemetrySummaryWire struct {
	DraftHash          string         `json:"draft_hash,omitempty"`
	DisplayedHash      string         `json:"displayed_hash,omitempty"`
	SentHash           string         `json:"sent_hash,omitempty"`
	UnresolvedEntities int            `json:"unresolved_entities"`
	InternalKeyLeaks   int            `json:"internal_key_leaks"`
	DiagnosticCounts   map[string]int `json:"diagnostic_counts,omitempty"`
	ObservationCounts  map[string]int `json:"observation_counts,omitempty"`
	HashMatch          bool           `json:"hash_match"`
}

// MarshalJSON encodes t as strictly anonymous JSON.
func (t TelemetrySummary) MarshalJSON() ([]byte, error) {
	return marshalCompactNoEscape(telemetrySummaryWire{
		DraftHash:          t.draftHash,
		DisplayedHash:      t.displayedHash,
		SentHash:           t.sentHash,
		UnresolvedEntities: t.unresolvedEntities,
		InternalKeyLeaks:   t.internalKeyLeaks,
		DiagnosticCounts:   t.diagnosticCounts,
		ObservationCounts:  t.observationCounts,
		HashMatch:          t.hashMatch,
	})
}

func shortHex12(full string) string {
	s := strings.ToLower(strings.TrimSpace(full))
	if !isValidSHA256Hex(s) {
		return ""
	}
	return s[:12]
}

// PreparedWrite is the deterministic, zero-LLM output of PrepareEnvelope.
type PreparedWrite struct {
	checked               bool
	audience              Audience
	audienceRegister      AudienceRegister
	channel               Channel
	origin                Origin
	scope                 PrivacyScope
	rendererVersion       string
	normalizedDraft       string
	baselineBody          string
	draftPayloadHash      string
	displayedPayloadHash  string
	slotTable             SlotTable
	asciiRuns             []string
	unresolvedRefs        []entityref.Ref
	unresolvedEntityCount int
	observations          []proto.VoiceLintObservation
	internalKeyLeakCount  int
	diagnostics           []Diagnostic
	visibleResult         Result
}

func (p PreparedWrite) Checked() bool                      { return p.checked }
func (p PreparedWrite) Audience() Audience                 { return p.audience }
func (p PreparedWrite) AudienceRegister() AudienceRegister { return p.audienceRegister }
func (p PreparedWrite) Channel() Channel                   { return p.channel }
func (p PreparedWrite) Origin() Origin                     { return p.origin }
func (p PreparedWrite) Scope() PrivacyScope                { return p.scope }
func (p PreparedWrite) RendererVersion() string            { return p.rendererVersion }
func (p PreparedWrite) NormalizedDraft() string            { return p.normalizedDraft }
func (p PreparedWrite) BaselineBody() string               { return p.baselineBody }
func (p PreparedWrite) DraftPayloadHash() string           { return p.draftPayloadHash }
func (p PreparedWrite) DisplayedPayloadHash() string       { return p.displayedPayloadHash }
func (p PreparedWrite) SlotTable() SlotTable               { return p.slotTable.clone() }
func (p PreparedWrite) ASCIIRuns() []string                { return slices.Clone(p.asciiRuns) }
func (p PreparedWrite) UnresolvedRefs() []entityref.Ref    { return slices.Clone(p.unresolvedRefs) }
func (p PreparedWrite) UnresolvedEntityCount() int         { return p.unresolvedEntityCount }
func (p PreparedWrite) Observations() []proto.VoiceLintObservation {
	return slices.Clone(p.observations)
}
func (p PreparedWrite) InternalKeyLeakCount() int { return p.internalKeyLeakCount }
func (p PreparedWrite) Diagnostics() []Diagnostic { return slices.Clone(p.diagnostics) }
func (p PreparedWrite) Result() Result            { return p.visibleResult }

// HasDiagnostic reports whether any diagnostic with code was recorded.
func (p PreparedWrite) HasDiagnostic(code DiagnosticCode) bool {
	for _, d := range p.diagnostics {
		if d.Code() == code {
			return true
		}
	}
	return false
}

// HasFindings reports whether any observation, internal key leak, unresolved entity, or diagnostic
// was recorded.
func (p PreparedWrite) HasFindings() bool {
	return len(p.observations) > 0 || p.internalKeyLeakCount > 0 || p.unresolvedEntityCount > 0 || len(p.diagnostics) > 0
}

// TelemetrySummary projects p into strictly anonymous counters and hashes, comparing
// DisplayedPayloadHash against sentPayloadHash when provided. Any non-SHA-256 sentPayloadHash is
// dropped to "" so arbitrary prose or error strings can never enter anonymous telemetry.
func (p PreparedWrite) TelemetrySummary(sentPayloadHash string) TelemetrySummary {
	diagCounts := make(map[string]int)
	for _, d := range p.diagnostics {
		if d.Valid() {
			diagCounts[d.Code().String()]++
		}
	}
	if len(diagCounts) == 0 {
		diagCounts = nil
	}
	obsCounts := make(map[string]int)
	for _, o := range p.observations {
		if o.Code.Valid() && o.Count > 0 {
			obsCounts[string(o.Code)] += o.Count
		}
	}
	if len(obsCounts) == 0 {
		obsCounts = nil
	}
	sent := strings.ToLower(strings.TrimSpace(sentPayloadHash))
	if !isValidSHA256Hex(sent) {
		sent = ""
	}
	match := sent != "" && VerifyPayloadHash(p.displayedPayloadHash, sent) == nil
	return TelemetrySummary{
		draftHash:          p.draftPayloadHash,
		displayedHash:      p.displayedPayloadHash,
		sentHash:           sent,
		unresolvedEntities: p.unresolvedEntityCount,
		internalKeyLeaks:   p.internalKeyLeakCount,
		diagnosticCounts:   diagCounts,
		observationCounts:  obsCounts,
		hashMatch:          match,
	}
}

// PrepareEnvelope runs Persona's Phase 1 v2 deterministic airlock preparation over env with zero
// LLM calls and zero external RPCs:
//   - Allocates positional immutable `\u27e6rN\u27e7` slots for authorized EntityRefs, Mentions, and
//     Links with fail-closed PrivacyScope / AccountScope isolation.
//   - Normalizes native channel `<at ...>` tags ONCE at ingress into `\u27e6rN\u27e7` (rejecting
//     and stripping malformed, nested, conflicting-ID, or unauthorized native tags).
//   - Extracts balanced-bracket technical ASCII runs for downstream audience-aware post-checks.
//   - Checks 1-line Ask and ContextRefs (plus optional CommunicationIntent) for missing_context /
//     unclear_ask diagnostics without fabricating context or upgrading review to signoff.
//   - Expands authorized `\u27e6rN\u27e7` placeholders into BaselineBody and checks dangerous URL
//     schemes, invisible BiDi/zero-width chars, unexpanded placeholders, and unresolved bare refs.
//   - Computes canonical DraftPayloadHash and DisplayedPayloadHash bound to RendererVersion.
func PrepareEnvelope(env Envelope) PreparedWrite {
	draftHash := CanonicalPayloadHash(env)

	slotOutcome := buildSlotTable(env)
	diags := append([]Diagnostic(nil), slotOutcome.diagnostics...)

	// Normalize native channel `<at ...>` tags ONCE at ingress so NormalizedDraft has zero raw `<at>`.
	normDraft, nativeDiags := NormalizeNativeTags(env.draft, slotOutcome.table)
	diags = append(diags, nativeDiags...)

	// Evaluate 1-line Ask and ContextRefs (plus optional CommunicationIntent) deterministically.
	if env.Audience().IsHumanExternal() && strings.TrimSpace(env.draft) != "" {
		hasAsk := strings.TrimSpace(env.ask) != ""
		hasContext := len(env.contextRefs) > 0
		if env.intent != nil && env.intent.Valid() {
			purpose := env.intent.Purpose()
			if purpose == PurposeReview || purpose == PurposeSignoff || purpose == PurposeAsk {
				if !hasContext && strings.TrimSpace(env.intent.WhyNow()) == "" && strings.TrimSpace(env.intent.Scope()) == "" {
					diags = append(diags, NewDiagnostic(DiagMissingContext, purpose.String(), "missing_context_refs"))
				}
				if !hasAsk && len(env.intent.decisions) == 0 {
					diags = append(diags, NewDiagnostic(DiagUnclearAsk, purpose.String(), "missing_ask"))
				}
			}
		} else {
			if !hasAsk {
				diags = append(diags, NewDiagnostic(DiagUnclearAsk, "envelope", "missing_ask"))
			}
			if !hasContext && !hasAsk {
				diags = append(diags, NewDiagnostic(DiagMissingContext, "envelope", "missing_context_refs"))
			}
		}
	}

	// Build deterministic BaselineBody by expanding authorized `\u27e6rN\u27e7` placeholders.
	baselineBody, _ := expandSlotPlaceholders(slotOutcome.table, env.policy.Format(), normDraft)

	// Extract deterministic technical ASCII runs from NormalizedDraft for post-check verification.
	asciiRuns := ExtractASCIIRuns(normDraft)

	// Scan raw draft, normalizedDraft, post-expansion baselineBody, subject, and changes for
	// dangerous URL schemes, invisible control characters, and leftover unexpanded placeholders.
	scanTexts := make([]string, 0, 4+len(env.changes))
	if env.draft != "" {
		scanTexts = append(scanTexts, env.draft)
	}
	if normDraft != "" && normDraft != env.draft {
		scanTexts = append(scanTexts, normDraft)
	}
	if baselineBody != "" && baselineBody != normDraft {
		scanTexts = append(scanTexts, baselineBody)
	}
	if env.target.Subject() != "" {
		scanTexts = append(scanTexts, env.target.Subject())
	}
	scanTexts = append(scanTexts, env.changes...)

	dangerousSchemeFound := false
	invisibleControlFound := false
	for _, s := range scanTexts {
		if !dangerousSchemeFound && hasDangerousURLScheme(s) {
			dangerousSchemeFound = true
		}
		if !invisibleControlFound && hasInvisibleControlChars(s) {
			invisibleControlFound = true
		}
	}
	if dangerousSchemeFound {
		diags = append(diags, NewDiagnostic(DiagDangerousURLScheme, "draft", "unsafe_url_scheme"))
	}
	if invisibleControlFound {
		diags = append(diags, NewDiagnostic(DiagInvisibleControlChars, "draft", "invisible_control_chars"))
	}
	seenLeftover := make(map[string]bool)
	for _, leftover := range findSlotPlaceholderIDs(baselineBody) {
		if !seenLeftover[leftover] {
			seenLeftover[leftover] = true
			diags = append(diags, NewDiagnostic(DiagUnauthorizedSlot, leftover, "unexpanded_placeholder"))
		}
	}

	displayedHash := draftHash
	if baselineBody != normalizeLF(env.draft) {
		displayedHash = CanonicalPayloadHash(env.withDraftBody(baselineBody))
	}

	// Run backwards-compatible Layer 1 PrepareVisibleWrite observation.
	policy := env.policy.clone()
	var visOpts []PrepareOption
	if baselineBody != "" {
		visOpts = append(visOpts, WithDeltaText(baselineBody))
	}
	var segments []string
	if env.target.Subject() != "" {
		segments = append(segments, env.target.Subject())
	}
	segments = append(segments, env.changes...)
	if len(segments) > 0 {
		visOpts = append(visOpts, WithDeltaSegments(segments))
	}
	if len(env.handlePrefixes) > 0 {
		visOpts = append(visOpts, WithHandlePrefixes(env.handlePrefixes))
	}
	if len(env.autolinks) > 0 {
		visOpts = append(visOpts, WithAutolinks(env.autolinks))
	}
	if len(env.humanRefs) > 0 {
		visOpts = append(visOpts, WithHumanRefs(env.humanRefs))
	}
	if len(env.refs) > 0 {
		visOpts = append(visOpts, WithEntityRefs(env.refs))
	}
	if env.handoff != nil && env.handoff.Valid() {
		visOpts = append(visOpts, WithHandoffPayload(*env.handoff))
	}
	visRes := PrepareVisibleWrite(policy, visOpts...)

	// Count unresolved entities without double-counting explicit unresolved EntityRefs against bare
	// MR/PR references in prose, subject, or changes.
	unresolvedRefKeys := make(map[string]struct{}, len(slotOutcome.unresolvedRefs))
	for _, r := range slotOutcome.unresolvedRefs {
		addEntityRefMatchKeys(unresolvedRefKeys, r)
	}
	authorizedRefKeys := make(map[string]struct{}, len(slotOutcome.table.slots))
	for _, s := range slotOutcome.table.slots {
		if s.Kind() == SlotEntityRef && s.Authorized() {
			addEntityRefMatchKeys(authorizedRefKeys, s.EntityRef())
		}
	}
	bareScanTexts := make([]string, 0, 2+len(env.changes))
	if baselineBody != "" {
		bareScanTexts = append(bareScanTexts, baselineBody)
	}
	if env.target.Subject() != "" {
		bareScanTexts = append(bareScanTexts, env.target.Subject())
	}
	bareScanTexts = append(bareScanTexts, env.changes...)
	bareUnresolved := countUnresolvedBareRefs(bareScanTexts, env.policy.Format(), unresolvedRefKeys, authorizedRefKeys, env.humanRefs)
	for range bareUnresolved {
		diags = append(diags, NewDiagnostic(DiagUnresolvedReference, "bare_ref", "unlinked_reference"))
	}
	unresolvedCount := len(slotOutcome.unresolvedRefs) + bareUnresolved

	return PreparedWrite{
		checked:               visRes.Checked(),
		audience:              env.Audience(),
		audienceRegister:      env.AudienceRegister(),
		channel:               env.channel,
		origin:                env.origin,
		scope:                 env.scope,
		rendererVersion:       env.RendererVersion(),
		normalizedDraft:       normDraft,
		baselineBody:          baselineBody,
		draftPayloadHash:      draftHash,
		displayedPayloadHash:  displayedHash,
		slotTable:             slotOutcome.table,
		asciiRuns:             asciiRuns,
		unresolvedRefs:        slotOutcome.unresolvedRefs,
		unresolvedEntityCount: unresolvedCount,
		observations:          visRes.Observations(),
		internalKeyLeakCount:  visRes.InternalKeyLeakCount(),
		diagnostics:           diags,
		visibleResult:         visRes,
	}
}

func addEntityRefMatchKeys(dst map[string]struct{}, ref entityref.Ref) {
	key := strings.ToLower(strings.TrimSpace(ref.MachineKey()))
	if key == "" {
		return
	}
	dst[key] = struct{}{}
	if ref.Kind() != entityref.KindPR() || strings.ContainsRune(key, '/') {
		return
	}
	trimmed := strings.TrimLeft(key, "!#")
	if digits, end, ok := scanShortPositiveDigits(trimmed, 0); ok && end == len(trimmed) {
		dst[digits] = struct{}{}
	}
}

func hasInvisibleControlChars(s string) bool {
	for _, r := range s {
		if isInvisibleControlRune(r) {
			return true
		}
	}
	return false
}

// countUnresolvedBareRefs counts distinct bare MR/PR numeric references in prose/subject/changes
// (outside code spans and URLs, e.g. "MR 88", "MR88", "PR #88", "!88") that are not already tracked
// in unresolvedRefKeys, not backed by an authorized EntityRef, and not exempted in humanRefs.
func countUnresolvedBareRefs(texts []string, format ContentFormat, unresolvedRefKeys, authorizedRefKeys map[string]struct{}, humanRefs []string) int {
	humanSet := make(map[string]struct{}, len(humanRefs))
	for _, hr := range humanRefs {
		if t := strings.ToLower(strings.TrimSpace(hr)); t != "" {
			humanSet[t] = struct{}{}
		}
	}

	seenDigits := make(map[string]struct{})
	for _, text := range texts {
		if strings.TrimSpace(text) == "" {
			continue
		}
		scrubbed := stripURLTokens(stripInlineAndFencedCode(text, format))
		n := len(scrubbed)
		for i := 0; i < n; i++ {
			if scrubbed[i] == '!' {
				if !isValidBangRefPrefix(scrubbed, i) {
					continue
				}
				digits, end, ok := scanShortPositiveDigits(scrubbed, i+1)
				if ok {
					recordBareRefDigits(digits, "!"+digits, seenDigits, unresolvedRefKeys, authorizedRefKeys, humanSet)
					i = end - 1
				}
				continue
			}
			if i+2 < n && (i == 0 || !isASCIIAlnum(scrubbed[i-1])) {
				two := strings.ToUpper(scrubbed[i : i+2])
				if two == "MR" || two == "PR" {
					j := i + 2
					for j < n && (scrubbed[j] == ' ' || scrubbed[j] == '\t') {
						j++
					}
					if j < n && (scrubbed[j] == '#' || scrubbed[j] == '!') {
						j++
						for j < n && (scrubbed[j] == ' ' || scrubbed[j] == '\t') {
							j++
						}
					}
					digits, end, ok := scanShortPositiveDigits(scrubbed, j)
					if ok {
						full := strings.TrimSpace(scrubbed[i:end])
						recordBareRefDigits(digits, full, seenDigits, unresolvedRefKeys, authorizedRefKeys, humanSet)
						i = end - 1
					}
				}
			}
		}
	}
	return len(seenDigits)
}

func isValidBangRefPrefix(s string, bangIdx int) bool {
	if bangIdx == 0 {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(s[:bangIdx])
	if unicode.IsSpace(prev) {
		return true
	}
	switch prev {
	case '(', '[', '{', '\uFF08', '\u3010', ',', '\uFF0C', ':', '\uFF1A', ';', '\uFF1B', '\u3001', '/':
		return true
	default:
		return false
	}
}

func recordBareRefDigits(digits, fullToken string, seen, unresolvedKeys, authorizedKeys, humanSet map[string]struct{}) {
	key := strings.ToLower(digits)
	if _, already := unresolvedKeys[key]; already {
		return
	}
	if _, authed := authorizedKeys[key]; authed {
		return
	}
	if _, exempt := humanSet[key]; exempt {
		return
	}
	if _, exempt := humanSet[strings.ToLower(fullToken)]; exempt {
		return
	}
	seen[key] = struct{}{}
}

func scanShortPositiveDigits(s string, start int) (string, int, bool) {
	if start >= len(s) || s[start] < '1' || s[start] > '9' {
		return "", start, false
	}
	end := start
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end-start > 8 {
		return "", start, false
	}
	if end < len(s) {
		next, _ := utf8.DecodeRuneInString(s[end:])
		if unicode.IsDigit(next) || (unicode.IsLetter(next) && !isCJKRune(next)) || next == '_' || next == '%' {
			return "", start, false
		}
	}
	return s[start:end], end, true
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func stripURLTokens(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if (i == 0 || !isASCIILetterByte(s[i-1])) && hasHTTPURLPrefix(s[i:]) {
			end := scanURLTokenEnd(s, i)
			b.WriteByte(' ')
			i = end
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
