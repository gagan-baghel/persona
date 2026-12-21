package outboundcompose

import (
	"strings"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// HookScreen is the authoritative, Composer-free verdict for one candidate
// returned by a domain-neutral outboundhook provider. It runs only the
// deterministic visiblewrite airlock guard sequence (fence/invisible rejection,
// slot/URL/mention integrity, single-pass slot rendering, retention and the
// post-expansion length budget). It never invokes a model, breaker, dialect
// detector or Group Review: those product signals are owned by the
// outbound-style extension and arrive back as classified hook annotations.
//
// A failed screen is fail-open: BaselineText is exactly the prepared original
// draft and Adopted is false with a closed, anonymous RejectCode.
type HookScreen struct {
	adopted      bool
	rejectCode   string
	text         string
	baselineText string
	guardCodes   []string
}

// Adopted reports whether the candidate passed every airlock stage.
func (s HookScreen) Adopted() bool { return s.adopted }

// RejectCode returns a closed, anonymous classification safe for logs when the
// candidate was rejected. It is empty when adopted.
func (s HookScreen) RejectCode() string { return s.rejectCode }

// Text returns the rendered, accepted candidate text when adopted; otherwise the
// deterministic baseline text.
func (s HookScreen) Text() string { return s.text }

// BaselineText returns the prepared original draft, always.
func (s HookScreen) BaselineText() string { return s.baselineText }

// GuardCodes returns the closed airlock diagnostic codes (defensive copy).
func (s HookScreen) GuardCodes() []string {
	return append([]string(nil), s.guardCodes...)
}

// ScreenHookCandidate runs the authoritative post-generation guard sequence over
// a provider candidate without invoking the model, breaker, dedup, dialect or
// Group Review. The caller fails open to s.BaselineText() on any rejection.
func ScreenHookCandidate(env visiblewrite.Envelope, pack ContextPack, candidate HookCandidate) HookScreen {
	prep := visiblewrite.PrepareEnvelope(env)
	baseline := prep.BaselineBody()
	pack = pack.bindForTarget(env.Scope(), env.Target().AccountScope())
	register := effectiveAudienceRegister(env, pack)
	groupReviewReq := GroupReviewRequired(env, pack)

	baselineScreen := func(code string, diags []visiblewrite.Diagnostic) HookScreen {
		return HookScreen{
			adopted:      false,
			rejectCode:   code,
			text:         baseline,
			baselineText: baseline,
			guardCodes:   closedGuardCodes(diags),
		}
	}

	candidateText := strings.TrimSpace(normalizeLF(candidate.text))
	if candidateText == "" {
		return baselineScreen("empty_candidate", nil)
	}

	// Reject newly wrapped fenced code blocks not present in draft.
	if !containsFencedCodeBlock(prep.NormalizedDraft()) && containsFencedCodeBlock(candidateText) {
		diags := []visiblewrite.Diagnostic{visiblewrite.NewDiagnostic(visiblewrite.DiagRawNativeTag, "fence", "unexpected fenced code block in composed output")}
		return baselineScreen(firstRejectCode(diags, "unexpected_code_fence"), diags)
	}

	// Reject newly introduced invisible BiDi/zero-width format runes or C0 controls.
	if hasDisallowedInvisibleOrControl(prep.NormalizedDraft(), candidateText) {
		diags := []visiblewrite.Diagnostic{visiblewrite.NewDiagnostic(visiblewrite.DiagInvisibleControlChars, "output", "disallowed invisible or control rune in composed output")}
		return baselineScreen(firstRejectCode(diags, "invisible_control_chars"), diags)
	}

	// Deterministic Integrity Guard (visiblewrite): slots, raw <at>, audience runs, URLs/@mentions.
	val := visiblewrite.ValidateComposedOutput(
		prep.SlotTable(),
		prep.NormalizedDraft(),
		candidateText,
		register,
		pack.AllowedSnippetTexts(),
		env.Policy().Format(),
	)
	if !val.Valid() {
		diags := val.Diagnostics()
		return baselineScreen(firstRejectCode(diags, "visiblewrite_guard_failed"), diags)
	}

	// Single-pass slot expansion before post-expansion retention and length checks.
	rendered, renderVal := visiblewrite.RenderSlots(prep.SlotTable(), env.Policy().Format(), candidateText)
	if !renderVal.Valid() {
		diags := renderVal.Diagnostics()
		return baselineScreen(firstRejectCode(diags, "slot_render_failed"), diags)
	}

	// Prevent silent mention/link drops, abnormal slot repetition, dropped draft URLs.
	if retentionDiags := validateSlotAndLinkRetention(prep, env.Policy().Format(), candidateText, rendered); len(retentionDiags) > 0 {
		return baselineScreen(firstRejectCode(retentionDiags, "slot_retention_failed"), retentionDiags)
	}

	// Post-expansion length budget with the same cold-start / group-review allowance.
	if visiblewrite.ExceedsLengthBudget(prep.BaselineBody(), rendered, pack.ColdStart() || groupReviewReq) {
		return baselineScreen("length_budget_exceeded", nil)
	}

	return HookScreen{
		adopted:      true,
		rejectCode:   "",
		text:         rendered,
		baselineText: baseline,
		guardCodes:   nil,
	}
}
