package outboundcompose

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// SkipDocBrief returns the byte-for-byte untouched baseline for a request the
// strict gate declined before any provider ran (ModeOff, owner-private scope,
// ineligible operation/body, or a missing dispatcher). It carries the closed
// skipped outcome the HTTP contract reports, with the same anonymous scope
// hashes and clock stamp as an adopted outcome; no provider annotation is
// attached because no candidate was considered.
func SkipDocBrief(
	now func() time.Time,
	env visiblewrite.Envelope,
	op DocOperation,
	rawBody string,
	mode Mode,
	kind OutcomeKind,
	reason FallbackReason,
) DocBriefResult {
	if now == nil {
		now = time.Now
	}
	if !mode.Valid() {
		mode = ModeOff
	}
	at := now()
	docRunes := utf8.RuneCountInString(strings.TrimSpace(normalizeLF(rawBody)))
	return DocBriefResult{
		finalDoc: rawBody,
		outcome: DocBriefOutcome{
			mode:             mode,
			operation:        op,
			kind:             kind,
			fallbackReason:   reason,
			actionHash:       HashAnonymous16(env.ActionID()),
			accountScopeHash: HashAnonymous16(strings.ToLower(strings.TrimSpace(env.Target().AccountScope()))),
			targetScopeHash:  HashAnonymous16(env.Scope().String()),
			latencyMs:        0,
			docRunes:         docRunes,
			recordedAt:       formatRecordedAt(at),
		},
	}
}

// AdoptHookBrief screens a proposal-brief provider candidate through Core's
// authoritative Decision Brief guards and re-assembles the canonical envelope.
//
// The bundled extension may return either a bare brief body or its own assembled
// envelope (marker + brief + separator + a trimmed copy of the raw document).
// Core never trusts that suffix: it extracts the brief portion, validates that
// through validateDocBriefCandidate, and re-assembles
//
//	DocBriefMarker + "\n" + brief + "\n\n---\n\n" + rawBody
//
// so rawBody stays byte-for-byte authoritative. On any guard failure or empty
// candidate the result is the untouched rawBody with Inserted()==false and NO
// provider hook codes: a discarded candidate's advisory annotations must never
// leak onto the unchanged baseline (Tracking #34534, PR-5.5 P2-1 discipline).
//
// providerCodes are the provider's legal annotation/guard codes (already
// classified by the adapter); they are carried on the result only on the
// validated branch for hint mapping and never merged into Core's canonical
// telemetry guard codes.
func AdoptHookBrief(
	now func() time.Time,
	env visiblewrite.Envelope,
	op DocOperation,
	rawBody, docTitle string,
	pack ContextPack,
	candidate HookCandidate,
	mode Mode,
	providerCodes []string,
) DocBriefResult {
	if now == nil {
		now = time.Now
	}
	start := now()
	if !mode.Valid() {
		mode = ModeEnforce
	}
	pack = pack.bindForTarget(env.Scope(), env.Target().AccountScope())
	if strings.TrimSpace(docTitle) == "" {
		docTitle = extractDocFirstHeadingTitle(rawBody)
	}
	docRunes := utf8.RuneCountInString(strings.TrimSpace(normalizeLF(rawBody)))

	makeOutcome := func(kind OutcomeKind, reason FallbackReason, modelID string, briefRunes int, inserted bool, guardCodes []string) DocBriefOutcome {
		at := now()
		latency := at.Sub(start).Milliseconds()
		if latency < 0 {
			latency = 0
		}
		return DocBriefOutcome{
			mode:             mode,
			operation:        op,
			kind:             kind,
			fallbackReason:   reason,
			actionHash:       HashAnonymous16(env.ActionID()),
			accountScopeHash: HashAnonymous16(strings.ToLower(strings.TrimSpace(env.Target().AccountScope()))),
			targetScopeHash:  HashAnonymous16(env.Scope().String()),
			modelID:          SanitizeModelID(candidate.modelID),
			latencyMs:        latency,
			docRunes:         docRunes,
			briefRunes:       briefRunes,
			inserted:         inserted,
			guardCodes:       guardCodes,
			recordedAt:       formatRecordedAt(at),
		}
	}
	untouched := func(kind OutcomeKind, reason FallbackReason, guardCodes []string) DocBriefResult {
		return DocBriefResult{
			finalDoc: rawBody,
			inserted: false,
			outcome:  makeOutcome(kind, reason, candidate.modelID, 0, false, guardCodes),
			// Rejected/empty candidates freeze no advisory provider codes.
			hookCodes: nil,
		}
	}

	providerText := strings.TrimSpace(normalizeLF(candidate.text))
	if providerText == "" {
		return untouched(OutcomeFallbackError, FallbackEmptyOutput, nil)
	}

	brief, extractCode := extractHookBriefBody(providerText, rawBody)
	if extractCode != "" {
		return untouched(OutcomeFallbackGuard, FallbackGuard, []string{extractCode})
	}
	if strings.TrimSpace(brief) == "" {
		return untouched(OutcomeFallbackError, FallbackEmptyOutput, nil)
	}

	guardCodes, isLengthErr := validateDocBriefCandidate(env, rawBody, docTitle, brief, pack)
	if len(guardCodes) > 0 {
		if isLengthErr {
			return untouched(OutcomeFallbackLengthBudget, FallbackLengthBudget, guardCodes)
		}
		return untouched(OutcomeFallbackGuard, FallbackGuard, guardCodes)
	}

	briefRunes := utf8.RuneCountInString(brief)
	codes := append([]string(nil), providerCodes...)
	if mode == ModeShadow {
		return DocBriefResult{
			finalDoc:  rawBody,
			briefText: brief,
			inserted:  false,
			outcome:   makeOutcome(OutcomeComposed, FallbackNone, candidate.modelID, briefRunes, false, nil),
			hookCodes: codes,
		}
	}

	finalDoc := DocBriefMarker + "\n" + brief + "\n\n---\n\n" + rawBody
	return DocBriefResult{
		finalDoc:  finalDoc,
		briefText: brief,
		inserted:  true,
		outcome:   makeOutcome(OutcomeComposed, FallbackNone, candidate.modelID, briefRunes, true, nil),
		hookCodes: codes,
	}
}

// extractHookBriefBody separates the brief portion from a provider candidate.
// It returns the bare brief body and an empty code on success; a non-empty code
// denotes an envelope-shape violation the caller should reject anonymously.
func extractHookBriefBody(providerText, rawBody string) (string, string) {
	if !strings.Contains(providerText, DocBriefMarker) {
		// Bare brief candidate.
		return providerText, ""
	}
	// A marker anywhere other than the very start is forged/embedded spoofing.
	if !strings.HasPrefix(providerText, DocBriefMarker) {
		return "", "embedded_brief_marker"
	}
	afterMarker := strings.TrimPrefix(providerText, DocBriefMarker)
	afterMarker = strings.TrimPrefix(afterMarker, "\n")

	sep := "\n\n---\n\n"
	normalizedRaw := strings.TrimSpace(normalizeLF(rawBody))

	// Prefer the separator whose suffix matches the authoritative raw body.
	for _, idx := range allStringIndices(afterMarker, sep) {
		brief := afterMarker[:idx]
		suffix := afterMarker[idx+len(sep):]
		if strings.TrimSpace(normalizeLF(suffix)) == normalizedRaw {
			return strings.TrimSpace(brief), ""
		}
	}
	// Fall back to the first separator; Core re-assembles the canonical suffix
	// anyway, so a mismatched provider suffix is discarded rather than trusted.
	if idx := strings.Index(afterMarker, sep); idx >= 0 {
		return strings.TrimSpace(afterMarker[:idx]), ""
	}
	// Marker with no separator: treat the remainder as the brief. The marker has
	// already been removed so the brief validator sees no marker token.
	return strings.TrimSpace(afterMarker), ""
}

func allStringIndices(s, sep string) []int {
	var out []int
	start := 0
	for {
		idx := strings.Index(s[start:], sep)
		if idx < 0 {
			return out
		}
		pos := start + idx
		out = append(out, pos)
		start = pos + len(sep)
	}
}
